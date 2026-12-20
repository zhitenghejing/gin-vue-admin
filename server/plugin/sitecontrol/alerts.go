package sitecontrol

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type alertSourceToken struct {
	// Older keys must still require a live VPN registration.
	Direct bool   `gorm:"not null;default:false"`
	SiteID string `gorm:"size:36;primaryKey"`
	Digest string `gorm:"size:64;not null;uniqueIndex"`
}

func (alertSourceToken) TableName() string { return "site_control_alert_source_tokens" }

type alertMessage struct {
	SiteName     string `json:"siteName" gorm:"size:255"`
	FirstIngress string `json:"firstIngress" gorm:"size:16"`
	LastIngress  string `json:"lastIngress" gorm:"size:16"`
	legacyVPNID  string

	CallStatus  string          `json:"callStatus" gorm:"size:24"`
	CallVersion uint            `json:"-"`
	CallShift   int             `json:"-"`
	CallDue     *time.Time      `json:"callDue" gorm:"index"`
	Calls       []onCallAttempt `json:"calls" gorm:"serializer:json;type:text"`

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
		// Before site normalization, token deliveries could be stored under the
		// VPN enrollment ID. Reuse those rows and recover both if both already exist.
		ids := []string{row.SiteID}
		if row.legacyVPNID != "" && row.legacyVPNID != row.SiteID {
			ids = append(ids, row.legacyVPNID)
		}
		event := tx.Model(&alertMessage{}).Where("tenant_id = ? AND site_id IN ? AND event_key = ?", row.TenantID, ids, row.EventKey).Session(&gorm.Session{})
		if len(ids) > 1 {
			var previous alertMessage
			if err := event.Select("id").Where("site_id = ?", row.legacyVPNID).Limit(1).Find(&previous).Error; err != nil {
				return err
			}
			if previous.ID != "" {
				return updateExistingAlert(event, row)
			}
		}
		if err := s.planCall(tx, &row, time.Now().UTC()); err != nil {
			return err
		}
		insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "site_id"}, {Name: "event_key"}}, DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		return updateExistingAlert(event, row)
	})
}

func updateExistingAlert(query *gorm.DB, row alertMessage) error {
	// Preserve the initial listener, including "unknown" for pre-upgrade data.
	if row.LastIngress != "" {
		if err := query.Where("last_ingress IS NULL OR last_ingress <> ?", row.LastIngress).Update("last_ingress", row.LastIngress).Error; err != nil {
			return err
		}
	}
	if row.RecoveredAt == nil {
		return nil
	}
	if err := stopOnCall(query); err != nil {
		return err
	}
	return query.Where("recovered_at IS NULL OR recovered_at < ?", *row.RecoveredAt).Update("recovered_at", *row.RecoveredAt).Error
}

// AlertVPNOrigin selects the protocol for the dedicated listener and the URL
// shown in the console. Existing mTLS event relays have no origin setting.
func AlertVPNOrigin(bind string) (string, error) {
	const key = "GVA_SITE_ALERT_VPN_ORIGIN"
	raw := strings.TrimSpace(os.Getenv(key))
	if bind == "" || raw == "" {
		return "", nil
	}
	if host, ok := strings.CutPrefix(raw, "http://"); ok {
		addr, err := netip.ParseAddrPort(host)
		if err != nil || !addr.Addr().Is4() || !addr.Addr().IsPrivate() || addr.Port() == 0 ||
			addr.String() != host || (!strings.HasPrefix(bind, "unix:") && host != bind) {
			return "", errors.New("VPN 报警 HTTP 地址须使用隧道私有 IPv4 和监听端口")
		}
		return raw, nil
	}
	origin := configuredOrigin(key, "")
	if origin == "" {
		return "", errors.New("VPN 报警接收地址无效")
	}
	return origin, nil
}

type alertListenerKey struct{}

// WithAlertListener marks a private listener in process, independent of any
// forwarded headers. This metadata never authorizes the sender.
func WithAlertListener(r *http.Request, vpn bool) *http.Request {
	name := "machine"
	if vpn {
		name = "vpn"
	}
	return r.WithContext(context.WithValue(r.Context(), alertListenerKey{}, name))
}

// AlertIngress identifies the listener handling this delivery.
func AlertIngress(ctx context.Context) string {
	if name, ok := ctx.Value(alertListenerKey{}).(string); ok {
		return name
	}
	return "public"
}

type alertSender struct {
	SiteID, Name, VPNID string
	Tenant              Tenant
}

func businessSender(db *gorm.DB, site Site) (alertSender, error) {
	sender := alertSender{SiteID: site.ID, Name: site.Name}
	if err := db.First(&sender.Tenant, "id = ?", site.TenantID).Error; err != nil {
		return alertSender{}, err
	}
	var install siteInstallation
	if err := db.Select("vpn_id").Where("site_id = ? AND address <> ?", site.ID, "").Limit(1).Find(&install).Error; err != nil {
		return alertSender{}, err
	}
	sender.VPNID = install.VPNID
	return sender, nil
}

func vpnSender(db *gorm.DB, id, address string, managed bool) (alertSender, error) {
	if address == "" {
		return alertSender{}, ErrDenied
	}
	if !managed {
		site, err := siteByID(db, id)
		if err != nil {
			return alertSender{}, err
		}
		return businessSender(db, site)
	}
	var vpn vpnManagedSite
	if err := db.First(&vpn, "id = ?", id).Error; err != nil {
		return alertSender{}, err
	}
	if vpn.TenantID == "" {
		return alertSender{}, ErrDenied
	}
	var install siteInstallation
	if err := db.Select("site_id", "address").Where("vpn_id = ?", id).Limit(1).Find(&install).Error; err != nil {
		return alertSender{}, err
	}
	if install.SiteID != "" {
		site, err := siteByID(db, install.SiteID)
		if err != nil {
			return alertSender{}, err
		}
		if site.TenantID != vpn.TenantID || install.Address != address {
			return alertSender{}, ErrDenied
		}
		return businessSender(db, site)
	}
	// An independent VPN registration must never be joined by customer name or IP.
	sender := alertSender{SiteID: id, Name: vpn.Name}
	err := db.First(&sender.Tenant, "id = ?", vpn.TenantID).Error
	return sender, err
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
		// A mapped installation has one key slot, whichever ID the client supplied.
		var install siteInstallation
		if err := tx.Select("vpn_id").Where("site_id = ? AND address <> ?", siteID, "").Limit(1).Find(&install).Error; err != nil {
			return err
		}
		if install.VPNID != "" {
			siteID = install.VPNID
		}
		entry := alertSourceToken{SiteID: siteID, Digest: credentialDigest(secret)}
		var sender alertSender
		address, managed, err := cfg.address(tx, siteID)
		if err != nil {
			return err
		}
		if address == "" {
			if install.VPNID != "" {
				return ErrDenied
			}
			var site Site
			if err := lock(tx).First(&site, "id = ?", siteID).Error; err != nil {
				return err
			}
			entry.Direct = true
			sender, err = businessSender(tx, site)
			if err != nil {
				return err
			}
		} else {
			sender, err = vpnSender(tx, siteID, address, managed)
			if err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "site_id"}}, DoUpdates: clause.AssignmentColumns([]string{"digest", "direct"}),
		}).Create(&entry).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, SiteID: sender.SiteID, TenantID: sender.Tenant.ID, Action: "alert.token.rotate"})
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

func tokenSender(db *gorm.DB, cfg *vpnConfig, authorization string) (alertSender, error) {
	scheme, secret, _ := strings.Cut(authorization, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return alertSender{}, ErrDenied
	}
	digest, err := vpnCredential(secret)
	if err != nil {
		return alertSender{}, err
	}
	var source alertSourceToken
	if err = db.First(&source, "digest = ?", digest).Error; err != nil {
		return alertSender{}, err
	}
	if source.Direct {
		site, err := siteByID(db, source.SiteID)
		if err != nil {
			return alertSender{}, err
		}
		return businessSender(db, site)
	}
	address, managed, err := cfg.address(db, source.SiteID)
	if err != nil {
		return alertSender{}, err
	}
	return vpnSender(db, source.SiteID, address, managed)
}

func (s Service) alertSource(r *http.Request, cfg *vpnConfig) (alertSender, error) {
	db := s.DB.WithContext(r.Context())
	auth := r.Header.Values("Authorization")
	if len(auth) > 1 {
		return alertSender{}, ErrDenied
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return tokenSender(db, cfg, r.Header.Get("Authorization"))
	}
	site, err := s.AuthenticateSite(r, false)
	if err != nil {
		return alertSender{}, err
	}
	if len(auth) == 1 {
		sender, err := tokenSender(db, cfg, auth[0])
		if err != nil {
			return alertSender{}, err
		}
		if sender.SiteID != site.ID || sender.Tenant.ID != site.TenantID {
			return alertSender{}, ErrDenied
		}
		return sender, nil
	}
	return businessSender(db, site)
}
