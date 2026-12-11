package sitecontrol

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type alertSourceToken struct {
	SiteID string `gorm:"size:36;primaryKey"`
	Digest string `gorm:"size:64;not null;uniqueIndex"`
}

func (alertSourceToken) TableName() string { return "site_control_alert_source_tokens" }

type alertMessage struct {
	ID           string     `json:"id" gorm:"size:36;primaryKey"`
	SiteID       string     `json:"siteId" gorm:"size:36;not null;uniqueIndex:site_alert_event"`
	EventKey     string     `json:"-" gorm:"size:64;not null;uniqueIndex:site_alert_event"`
	IncidentID   string     `json:"incidentId,omitempty" gorm:"size:36"`
	TenantID     string     `json:"tenantId" gorm:"size:36;not null;index"`
	CustomerName string     `json:"customerName" gorm:"size:255;not null"`
	DeviceName   string     `json:"deviceName" gorm:"size:255"`
	DeviceIdent  string     `json:"deviceIdent" gorm:"size:255"`
	DeviceType   string     `json:"deviceType" gorm:"size:120"`
	RuleName     string     `json:"ruleName" gorm:"size:255;not null"`
	Summary      string     `json:"summary" gorm:"type:text"`
	Details      string     `json:"details" gorm:"type:text"`
	TriggerValue string     `json:"triggerValue" gorm:"size:255"`
	Severity     int        `json:"severity" gorm:"not null"`
	TriggeredAt  int64      `json:"triggeredAt" gorm:"not null;index"`
	RecoveredAt  *int64     `json:"recoveredAt"`
	ReadAt       *time.Time `json:"readAt"`
	ReadBy       uint       `json:"-"`
	HandledAt    *time.Time `json:"handledAt"`
	HandledBy    uint       `json:"-"`
	HandlerName  string     `json:"handlerName" gorm:"size:255"`
	RootCause    string     `json:"rootCause" gorm:"size:255"`
	Handling     string     `json:"handling" gorm:"type:text"`
	FollowUp     string     `json:"followUp" gorm:"type:text"`
}

func (alertMessage) TableName() string { return "site_control_alert_messages" }

type nightingaleAlert struct {
	IncidentID       string            `json:"incident_id"`
	Hash             string            `json:"hash"`
	ID               int64             `json:"id"`
	Severity         int               `json:"severity"`
	RuleName         string            `json:"rule_name"`
	RuleNote         string            `json:"rule_note"`
	TargetIdent      string            `json:"target_ident"`
	TargetNote       string            `json:"target_note"`
	Category         string            `json:"cate"`
	TriggerValue     string            `json:"trigger_value"`
	TriggerTime      int64             `json:"trigger_time"`
	FirstTriggerTime int64             `json:"first_trigger_time"`
	LastEvalTime     int64             `json:"last_eval_time"`
	RecoverTime      int64             `json:"recover_time"`
	IsRecovered      bool              `json:"is_recovered"`
	Annotations      map[string]string `json:"annotations"`
	Labels           map[string]string `json:"tags_map"`
	Tags             []string          `json:"tags"`
}

func alertText(max int, values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			for index := range value {
				if max == 0 {
					return value[:index]
				}
				max--
			}
			return value
		}
	}
	return ""
}

func (event nightingaleAlert) label(key string) string {
	if value := event.Labels[key]; value != "" {
		return value
	}
	for _, tag := range event.Tags {
		name, value, ok := strings.Cut(tag, "=")
		if ok && name == key {
			return value
		}
	}
	return ""
}

func (event nightingaleAlert) message(siteID string, tenant Tenant) (alertMessage, error) {
	const lastUnixSecond = 253402300799
	start := event.FirstTriggerTime
	if start == 0 {
		start = event.TriggerTime
	}
	rule := alertText(255, event.RuleName)
	if start <= 0 || start > lastUnixSecond || rule == "" {
		return alertMessage{}, ErrInvalid
	}
	var incidentID, eventKey string
	switch {
	case event.IncidentID != "":
		incident, err := uuid.Parse(event.IncidentID)
		if err != nil || len(event.IncidentID) != 36 {
			return alertMessage{}, ErrInvalid
		}
		incidentID = incident.String()
		eventKey = "incident:" + incidentID
	case event.Hash != "" && len(event.Hash) <= 256:
		eventKey = "hash:" + event.Hash + ":" + strconv.FormatInt(start, 10)
	case event.ID > 0:
		eventKey = "event:" + strconv.FormatInt(event.ID, 10) + ":" + strconv.FormatInt(start, 10)
	default:
		return alertMessage{}, ErrInvalid
	}
	row := alertMessage{
		ID: uuid.NewString(), SiteID: siteID, TenantID: tenant.ID, CustomerName: tenant.Name,
		EventKey: credentialDigest(eventKey), IncidentID: incidentID, Severity: event.Severity,
		TriggeredAt: start, RuleName: rule, TriggerValue: alertText(255, event.TriggerValue),
		DeviceName:  alertText(255, event.label("device_name"), event.TargetNote, event.label("hostname"), event.TargetIdent, event.label("ident"), event.label("instance")),
		DeviceIdent: alertText(255, event.TargetIdent, event.label("ident"), event.label("instance")),
		DeviceType:  alertText(120, event.label("device_type"), event.Category),
		Summary:     alertText(1000, event.Annotations["summary"], event.Annotations["description"], event.RuleNote, rule),
		Details:     alertText(4000, event.Annotations["description"], event.RuleNote),
	}
	if event.IsRecovered {
		recovery := event.RecoverTime
		if recovery == 0 {
			recovery = event.LastEvalTime
		}
		if recovery < start || recovery > lastUnixSecond {
			return alertMessage{}, ErrInvalid
		}
		row.RecoveredAt = &recovery
	}
	return row, nil
}

func (s Service) saveAlert(ctx context.Context, row alertMessage) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "site_id"}, {Name: "event_key"}}, DoNothing: true}).Create(&row)
		if insert.Error != nil || row.RecoveredAt == nil {
			return insert.Error
		}
		return tx.Model(&alertMessage{}).
			Where("site_id = ? AND event_key = ?", row.SiteID, row.EventKey).
			Where("recovered_at IS NULL OR recovered_at < ?", *row.RecoveredAt).
			Update("recovered_at", *row.RecoveredAt).Error
	})
}

func alertVPNCustomer(db *gorm.DB, cfg *vpnConfig, siteID string) (Tenant, error) {
	address, managed, err := cfg.address(db, siteID)
	if err != nil {
		return Tenant{}, err
	}
	if address == "" {
		return Tenant{}, ErrDenied
	}
	tenant, err := vpnCustomer(db, siteID, managed)
	if (err == nil && tenant.ID == "") || errors.Is(err, gorm.ErrRecordNotFound) {
		return Tenant{}, ErrDenied
	}
	return tenant, err
}

func (s Service) issueAlertToken(ctx context.Context, cfg *vpnConfig, actor uint, siteID string) (string, error) {
	if !idOK(siteID) {
		return "", ErrInvalid
	}
	defer cfg.lockManagedSites()()
	secret, err := credentialSecret()
	if err != nil {
		return "", err
	}
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tenant, err := alertVPNCustomer(tx, cfg, siteID)
		if err != nil {
			return err
		}
		entry := alertSourceToken{SiteID: siteID, Digest: credentialDigest(secret)}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "site_id"}}, DoUpdates: clause.AssignmentColumns([]string{"digest"}),
		}).Create(&entry).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, SiteID: siteID, TenantID: tenant.ID, Action: "alert.token.rotate"})
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

func (s Service) alertSource(r *http.Request, cfg *vpnConfig) (string, Tenant, error) {
	db := s.DB.WithContext(r.Context())
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 {
		site, err := s.AuthenticateSite(r, false)
		if err != nil {
			return "", Tenant{}, err
		}
		var tenant Tenant
		err = db.First(&tenant, "id = ?", site.TenantID).Error
		return site.ID, tenant, err
	}
	scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", Tenant{}, ErrDenied
	}
	digest, err := vpnCredential(secret)
	if err != nil {
		return "", Tenant{}, err
	}
	var source alertSourceToken
	err = db.First(&source, "digest = ?", digest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", Tenant{}, ErrDenied
	}
	if err != nil {
		return "", Tenant{}, err
	}
	tenant, err := alertVPNCustomer(db, cfg, source.SiteID)
	return source.SiteID, tenant, err
}
