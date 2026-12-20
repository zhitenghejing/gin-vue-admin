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
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

type onCallShift struct {
	Days     []int           `json:"days"` // Monday = 1
	Start    string          `json:"start"`
	End      string          `json:"end"`
	Contacts []onCallContact `json:"contacts"`
}

type onCallPolicy struct {
	TenantID        string        `json:"tenantId" gorm:"size:36;primaryKey"`
	Version         uint          `json:"version"`
	Enabled         bool          `json:"enabled"`
	IncludeWarnings bool          `json:"includeWarnings"`
	TimeoutSeconds  int           `json:"timeoutSeconds"`
	Shifts          []onCallShift `json:"shifts" gorm:"serializer:json;type:text"`
}

func (onCallPolicy) TableName() string { return "site_control_on_call_policies" }

type onCallSettings struct {
	GatewayReady bool           `json:"gatewayReady"`
	Tenants      []Tenant       `json:"tenants"`
	Policies     []onCallPolicy `json:"policies"`
}

var onCallPhone = regexp.MustCompile(`^\+?[0-9]{7,15}$`)

func (p onCallPolicy) validate() error {
	if !idOK(p.TenantID) || p.TimeoutSeconds < 30 || p.TimeoutSeconds > 300 || len(p.Shifts) > 32 || p.Enabled && len(p.Shifts) == 0 {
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
	local := now.In(time.FixedZone("CST", 8*3600))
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
	out := onCallSettings{GatewayReady: s.onCall != nil}
	db := s.DB.WithContext(ctx)
	if err := db.Order("name, id").Find(&out.Tenants).Error; err != nil {
		return out, err
	}
	err := db.Find(&out.Policies).Error
	return out, err
}

func findPolicy(db *gorm.DB, tenant string) (onCallPolicy, error) {
	var policy onCallPolicy
	err := db.Where("tenant_id = ?", tenant).Limit(1).Find(&policy).Error
	return policy, err
}

func (s Service) saveOnCall(ctx context.Context, actor uint, p onCallPolicy) error {
	if p.Shifts == nil {
		p.Shifts = []onCallShift{}
	}
	if err := p.validate(); err != nil {
		return err
	}
	if p.Enabled && s.onCall == nil {
		return fmt.Errorf("%w，未配置外呼网关", ErrUnavailable)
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
		p.Version++
		if err := tx.Save(&p).Error; err != nil {
			return err
		}
		if err := stopOnCall(tx.Where("tenant_id = ?", p.TenantID)); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: p.TenantID, Action: "alert.oncall.save"})
	})
}

type onCallAttempt struct {
	CallID      string    `json:"callId"`
	Name        string    `json:"name"`
	MaskedPhone string    `json:"maskedPhone"`
	StartedAt   time.Time `json:"startedAt"`
	Result      string    `json:"result"`
	UpdatedAt   time.Time `json:"updatedAt"`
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
	if err != nil || !policy.Enabled || row.Severity == 2 && !policy.IncludeWarnings {
		return err
	}
	row.CallShift = policy.shiftAt(now)
	switch {
	case s.onCall == nil:
		row.CallStatus = "unavailable"
	case row.CallShift < 0:
		row.CallStatus = "off_duty"
	default:
		row.CallVersion = policy.Version
		row.CallStatus = "pending"
		row.CallDue = &now
	}
	return nil
}
