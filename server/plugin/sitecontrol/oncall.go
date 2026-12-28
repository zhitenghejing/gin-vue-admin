package sitecontrol

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

type onCallContact struct {
	DialMode   string `json:"dialMode,omitempty"`
	Level      int    `json:"level,omitempty"`
	EmployeeID string `json:"employeeId,omitempty"`
	EngineerID uint   `json:"engineerId,omitempty"`
	Name       string `json:"name"`
	Phone      string `json:"phone"`
}

type onCallShift struct {
	Days     []int           `json:"days"` // Monday = 1
	Start    string          `json:"start"`
	End      string          `json:"end"`
	Contacts []onCallContact `json:"contacts"`
}

type onCallPolicy struct {
	Gateway         *customerGateway  `json:"gateway,omitempty" gorm:"serializer:json;type:text"`
	GatewayPassword string            `json:"gatewayPassword,omitempty" gorm:"-"`
	SealedPass      string            `json:"-" gorm:"type:text"`
	TenantID        string            `json:"tenantId" gorm:"size:36;primaryKey"`
	Version         uint              `json:"version"`
	Enabled         bool              `json:"enabled"`
	IncludeWarnings bool              `json:"includeWarnings"`
	TimeoutSeconds  int               `json:"timeoutSeconds"`
	Mode            string            `json:"mode,omitempty" gorm:"size:24"`
	AfterHours      *afterHoursPolicy `json:"afterHours,omitempty" gorm:"serializer:json;type:text"`
	Shifts          []onCallShift     `json:"shifts" gorm:"serializer:json;type:text"`
}

func (onCallPolicy) TableName() string { return "site_control_on_call_policies" }

type onCallSettings struct {
	CallbackURL  string                 `json:"callbackUrl"`
	LastCallback map[string]time.Time   `json:"lastCallback"`
	Calendars    map[int]onCallCalendar `json:"calendars"`
	Endpoints    []string               `json:"endpoints"`
	Preview      bool                   `json:"preview"`
	Engineers    []onCallEngineer       `json:"engineers,omitempty"`
	Provider     string                 `json:"provider"`
	GatewayReady bool                   `json:"gatewayReady"`
	Tenants      []Tenant               `json:"tenants"`
	Policies     []onCallPolicy         `json:"policies"`
}

var onCallPhone = regexp.MustCompile(`^\+?[0-9]{7,15}$`)

func (p onCallPolicy) validate() error {
	if !idOK(p.TenantID) {
		return ErrInvalid
	}
	if p.AfterHours != nil {
		return p.AfterHours.validateContacts(p.Enabled)
	}
	if p.TimeoutSeconds < 30 || p.TimeoutSeconds > 300 || len(p.Shifts) > 32 || p.Enabled && len(p.Shifts) == 0 {
		return fmt.Errorf("%w，请选择客户、设置班次和 30–300 秒的确认时限", ErrInvalid)
	}
	var occupied [7 * 1440]bool
	for _, shift := range p.Shifts {
		start, err := time.Parse("15:04", shift.Start)
		end, endErr := time.Parse("15:04", shift.End)
		if err != nil || endErr != nil || len(shift.Start) != 5 || len(shift.End) != 5 || len(shift.Days) == 0 || len(shift.Days) > 7 || len(shift.Contacts) == 0 || len(shift.Contacts) > 5 {
			return fmt.Errorf("%w，每班需设置星期、起止时间和 1–5 位值班人", ErrInvalid)
		}
		duration := int(end.Sub(start).Minutes())
		if duration <= 0 {
			duration += 1440
		}
		for _, day := range shift.Days {
			if day < 1 || day > 7 {
				return ErrInvalid
			}
			begin := (day-1)*1440 + start.Hour()*60 + start.Minute()
			for i := begin; i < begin+duration; i++ {
				slot := i % len(occupied)
				if occupied[slot] {
					return fmt.Errorf("%w，值班时间重叠，请检查跨天班次", ErrInvalid)
				}
				occupied[slot] = true
			}
		}
		seen := map[string]bool{}
		for i := range shift.Contacts {
			contact := &shift.Contacts[i]
			if !textField(&contact.Name, 40) || !onCallPhone.MatchString(contact.Phone) || seen[strings.TrimPrefix(contact.Phone, "+")] {
				return fmt.Errorf("%w，请填写姓名和 7–15 位电话号码，同班号码不可重复", ErrInvalid)
			}
			seen[strings.TrimPrefix(contact.Phone, "+")] = true
		}
	}
	return nil
}

// Shifts belong to the day they start. Equal endpoints cover a full day.
func (p onCallPolicy) shiftAt(now time.Time) int {
	local := now.In(beijing)
	day := (int(local.Weekday())+6)%7 + 1
	clock := local.Format("15:04")
	for i, s := range p.Shifts {
		for _, d := range s.Days {
			if s.Start < s.End {
				if day == d && clock >= s.Start && clock < s.End {
					return i
				}
			} else if day == d && clock >= s.Start || day == d%7+1 && clock < s.End {
				return i
			}
		}
	}
	return -1
}

func (s Service) onCallSettings(ctx context.Context) (onCallSettings, error) {
	out := onCallSettings{Calendars: onCallCalendars, Endpoints: s.endpoints(), GatewayReady: s.onCall != nil && s.onCall.provider() == "", Provider: s.onCall.provider()}
	// The customer gateway is available without any instance-wide provider.
	if s.onCall == nil {
		out.Provider = call123
	}
	db := s.DB.WithContext(ctx)
	if err := db.Order("name, id").Find(&out.Tenants).Error; err != nil {
		return out, err
	}
	if err := db.Find(&out.Policies).Error; err != nil {
		return out, err
	}
	out.CallbackURL = defaultCall123CallbackURL()
	var latest []struct {
		TenantID string
		LastNS   int64
	}
	if err := db.Model(&callReceipt{}).Select("tenant_id, MAX(finished_ns) AS last_ns").Where("answer <> ?", "").Group("tenant_id").Scan(&latest).Error; err != nil {
		return out, err
	}
	out.LastCallback = make(map[string]time.Time)
	for _, r := range latest {
		out.LastCallback[r.TenantID] = time.Unix(0, r.LastNS).UTC()
	}
	var defaults *customerGatewaySeed
	var checked bool
	var err error
	for i := range out.Policies {
		p := &out.Policies[i]
		if p.AfterHours == nil || s.gatewayAvailable(*p) {
			continue
		}
		p.Enabled = false
		if p.Gateway != nil {
			continue
		}
		if !checked {
			defaults, err = s.customerGatewaySeed()
			if err != nil {
				return out, err
			}
			checked = true
		}
		if defaults != nil {
			p.Gateway = &defaults.customerGateway
			p.Mode = call123
		}
	}
	out.Engineers, err = s.onCallEngineers(db)
	return out, err
}

func findPolicy(db *gorm.DB, tenant string) (onCallPolicy, error) {
	var policy onCallPolicy
	err := db.Where("tenant_id = ?", tenant).Limit(1).Find(&policy).Error
	return policy, err
}

func (s Service) saveOnCall(ctx context.Context, actor uint, p onCallPolicy) error {
	if p.AfterHours != nil {
		p.Shifts = nil
		p.IncludeWarnings = false
		p.TimeoutSeconds = 0
		p.Mode = call123
		if err := p.AfterHours.normalizeContacts(); err != nil {
			return err
		}
	} else {
		p.Mode = ""
	}
	if p.Shifts == nil {
		p.Shifts = []onCallShift{}
	}
	if !idOK(p.TenantID) {
		return ErrInvalid
	}
	if p.AfterHours != nil && p.Enabled && p.Gateway == nil {
		return fmt.Errorf("%w，请先配置客户电话接口", ErrInvalid)
	}
	if p.Enabled && p.Mode == call123 && p.Gateway.callbackURL() == "" {
		return fmt.Errorf("%w，请检查公网报警地址", ErrUnavailable)
	}
	if p.Enabled && !s.gatewayAvailable(p) {
		return fmt.Errorf("%w，请配置匹配的外呼接口", ErrUnavailable)
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&Tenant{}, "id = ?", p.TenantID).Error; err != nil {
			return err
		}
		prior, err := findPolicy(tx, p.TenantID)
		if err != nil {
			return err
		}
		if prior.Version != p.Version {
			return ErrConflict
		}
		if prior.AfterHours != nil && p.AfterHours == nil {
			return ErrInvalid
		}
		if err := s.resolveContacts(tx, &p); err != nil {
			return err
		}
		if err := p.validate(); err != nil {
			return err
		}
		if err := s.saveGateway(&p, prior); err != nil {
			return err
		}
		if prior.Version == 0 {
			// A draft from before a delete must not match a recreated policy.
			p.Version = uint(time.Now().UnixMicro())
		} else {
			p.Version++
		}
		if err := tx.Save(&p).Error; err != nil {
			return err
		}
		if err := stopOnCall(tx.Where("tenant_id = ?", p.TenantID)); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: p.TenantID, Action: "alert.oncall.save"})
	})
}

// Immediate edits must not submit unrelated, unfinished form fields.
type onCallAdjustment struct {
	policyRef
	Enabled    *bool             `json:"enabled,omitempty"`
	Exceptions map[string]string `json:"exceptions,omitempty"`
}

func (s Service) adjustOnCall(ctx context.Context, actor uint, input onCallAdjustment) (policyRef, error) {
	ref := input.policyRef
	if !idOK(ref.TenantID) || ref.Version == 0 || (input.Enabled == nil) == (input.Exceptions == nil) {
		return ref, ErrInvalid
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&Tenant{}, "id = ?", ref.TenantID).Error; err != nil {
			return err
		}
		p, err := findPolicy(lock(tx), ref.TenantID)
		if err != nil {
			return err
		}
		if p.Version != ref.Version {
			return ErrConflict
		}
		if p.AfterHours == nil || p.Mode != call123 {
			return fmt.Errorf("%w，请先保存客户电话策略", ErrInvalid)
		}
		action := "alert.oncall.calendar"
		fields := []string{"version"}
		if input.Enabled != nil {
			if p.Enabled == *input.Enabled {
				return nil
			}
			p.Enabled = *input.Enabled
			action = "alert.oncall.disable"
			fields = append(fields, "enabled")
			if p.Enabled {
				action = "alert.oncall.enable"
				if err := p.validate(); err != nil {
					return err
				}
				if err := s.resolveContacts(tx, &p); err != nil {
					return err
				}
				if _, err := s.gatewayFor(p); err != nil {
					return fmt.Errorf("%w，请核对客户电话接口", ErrUnavailable)
				}
			}
		} else {
			if err := validateExceptions(input.Exceptions); err != nil {
				return err
			}
			p.AfterHours.Exceptions = input.Exceptions
			fields = append(fields, "after_hours")
		}
		p.Version++
		result := tx.Model(&p).Where("tenant_id = ? AND version = ?", ref.TenantID, ref.Version).Select(fields).Updates(&p)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrConflict
		}
		queue := tx.Model(&alertMessage{}).Where("tenant_id = ? AND call_due IS NOT NULL", ref.TenantID)
		if input.Enabled != nil {
			if err := stopOnCall(queue); err != nil {
				return err
			}
		} else {
			// An incident keeps the calendar decision made when it was received.
			if err := queue.Where("call_version = ? AND call_mode = ?", ref.Version, p.Mode).Update("call_version", p.Version).Error; err != nil {
				return err
			}
		}
		ref.Version = p.Version
		return recordAudit(tx, Audit{ActorID: actor, TenantID: p.TenantID, Action: action})
	})
	return ref, err
}

type onCallAttempt struct {
	DialedPhone string `json:"dialedPhone,omitempty"`
	DialArea    string `json:"dialArea,omitempty"`
	DialMode    string `json:"dialMode,omitempty"`
	Prefixed    bool   `json:"prefixed,omitempty"`

	CSID        string     `json:"csid,omitempty"`
	Deadline    *time.Time `json:"deadline,omitempty"`
	SubmittedAt *time.Time `json:"submittedAt,omitempty"`
	Submit      string     `json:"submit,omitempty"`
	Answer      string     `json:"answer,omitempty"`
	Assigned    bool       `json:"assigned,omitempty"`
	Level       int        `json:"level,omitempty"`
	CallID      string     `json:"callId"`
	Name        string     `json:"name"`
	MaskedPhone string     `json:"maskedPhone"`
	StartedAt   time.Time  `json:"startedAt"`
	Result      string     `json:"result"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func stopOnCall(query *gorm.DB) error {
	return query.Model(&alertMessage{}).Where("call_due IS NOT NULL").Updates(map[string]any{"call_due": nil, "call_status": "stopped"}).Error
}

// Queue in the same insert as the alert so duplicate webhooks never re-arm it.
func (s Service) planCall(tx *gorm.DB, row *alertMessage, now time.Time) error {
	if row.RecoveredAt != nil {
		return nil
	}
	policy, err := findPolicy(tx, row.TenantID)
	if err != nil || !policy.Enabled {
		return err
	}
	if !s.gatewayAvailable(policy) {
		row.CallStatus = "unavailable"
		return nil
	}
	if policy.AfterHours != nil {
		row.planAfterHours(policy, now)
		return nil
	}
	if row.Severity == 2 && !policy.IncludeWarnings {
		return nil
	}
	row.CallShift = policy.shiftAt(now)
	switch {
	case row.CallShift < 0:
		row.CallStatus = "off_duty"
	default:
		row.CallVersion = policy.Version
		row.CallStatus = "pending"
		row.CallDue = &now
	}
	return nil
}
