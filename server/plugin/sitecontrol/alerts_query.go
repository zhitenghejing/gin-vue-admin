package sitecontrol

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

type alertQuery struct {
	actor *Actor // server-only scope; never bound from request

	Keyword  string `form:"q"`
	Severity int    `form:"severity"`
	Status   string `form:"status"`
	Read     string `form:"read"`
	From     int64  `form:"from"`
	To       int64  `form:"to"`
	Page     int    `form:"page,default=1"`
	PageSize int    `form:"pageSize,default=20"`
}

type alertPage struct {
	ReadOnly bool           `json:"readOnly"`
	List     []alertMessage `json:"list"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
}

var alertSearchEscape = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func (s Service) alerts(ctx context.Context, filter alertQuery) (alertPage, error) {
	out := alertPage{List: []alertMessage{}, Page: filter.Page, PageSize: filter.PageSize}
	keyword := strings.TrimSpace(filter.Keyword)
	if filter.Page < 1 || filter.Page > 100000 || filter.PageSize < 1 || filter.PageSize > 100 ||
		filter.Severity < 0 || filter.Severity > 2 || utf8.RuneCountInString(keyword) > 120 ||
		filter.From < 0 || filter.To < 0 || filter.To != 0 && filter.From >= filter.To {
		return out, ErrInvalid
	}
	query := s.DB.WithContext(ctx).Model(&alertMessage{})
	if filter.actor != nil {
		out.ReadOnly = true
		person, err := personForActor(s.DB.WithContext(ctx), *filter.actor)
		if err != nil {
			if err == ErrDenied {
				return out, nil
			}
			return out, err
		}
		assigned := s.DB.Model(&CustomerAssignment{}).Select("tenant_id").Where("person_id = ? AND admin_user_id = ? AND active = ?", person.ID, filter.actor.ID, true)
		query = query.Where("tenant_id IN (?)", assigned)
	}
	if keyword != "" {
		pattern := "%" + alertSearchEscape.Replace(strings.ToLower(keyword)) + "%"
		query = query.Where(`(LOWER(customer_name) LIKE ? ESCAPE '!' OR LOWER(site_name) LIKE ? ESCAPE '!' OR LOWER(site_id) LIKE ? ESCAPE '!' OR LOWER(device_name) LIKE ? ESCAPE '!'
			OR LOWER(device_ident) LIKE ? ESCAPE '!' OR LOWER(device_type) LIKE ? ESCAPE '!'
			OR LOWER(rule_name) LIKE ? ESCAPE '!' OR LOWER(summary) LIKE ? ESCAPE '!')`,
			pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	if filter.Severity != 0 {
		query = query.Where("severity = ?", filter.Severity)
	}
	switch filter.Status {
	case "":
	case "firing":
		query = query.Where("recovered_at IS NULL")
	case "recovered":
		query = query.Where("recovered_at IS NOT NULL")
	default:
		return out, ErrInvalid
	}
	switch filter.Read {
	case "":
	case "unread":
		query = query.Where("read_at IS NULL")
	case "read":
		query = query.Where("read_at IS NOT NULL")
	default:
		return out, ErrInvalid
	}
	if filter.From > 0 {
		query = query.Where("triggered_at >= ?", filter.From)
	}
	if filter.To > 0 {
		query = query.Where("triggered_at < ?", filter.To)
	}
	if err := query.Count(&out.Total).Error; err != nil {
		return out, err
	}
	err := query.Order("triggered_at DESC, id DESC").Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).Find(&out.List).Error
	if out.ReadOnly {
		// A live Call123 receipt ID can be used to acknowledge a call.
		for _, row := range out.List {
			for i := range row.Calls {
				row.Calls[i].CSID = ""
			}
		}
	} else if err == nil {
		err = loadDialedPhones(s.DB.WithContext(ctx), out.List)
	}
	return out, err
}

func (s Service) markAlertsRead(ctx context.Context, actor uint, ids []string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return ErrInvalid
	}
	for _, id := range ids {
		if !idOK(id) {
			return ErrInvalid
		}
	}
	return s.DB.WithContext(ctx).Model(&alertMessage{}).Where("id IN ? AND read_at IS NULL", ids).
		Updates(map[string]any{"read_at": time.Now().UTC(), "read_by": actor}).Error
}

type alertHandling struct {
	ID        string `json:"id"`
	RootCause string `json:"rootCause"`
	Handling  string `json:"handling"`
	FollowUp  string `json:"followUp"`
}

func (s Service) handleAlert(ctx context.Context, actor uint, name string, input alertHandling) error {
	input.RootCause = strings.TrimSpace(input.RootCause)
	input.Handling = strings.TrimSpace(input.Handling)
	input.FollowUp = strings.TrimSpace(input.FollowUp)
	if !idOK(input.ID) || input.Handling == "" || utf8.RuneCountInString(input.RootCause) > 255 ||
		utf8.RuneCountInString(input.Handling) > 2000 || utf8.RuneCountInString(input.FollowUp) > 2000 {
		return ErrInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := stopOnCall(tx.Where("id = ?", input.ID)); err != nil {
			return err
		}
		result := tx.Model(&alertMessage{}).Where("id = ?", input.ID).Updates(map[string]any{
			"handled_at": time.Now().UTC(), "handled_by": actor, "handler_name": alertText(255, name),
			"root_cause": input.RootCause, "handling": input.Handling, "follow_up": input.FollowUp,
		})
		if result.Error == nil && result.RowsAffected == 0 {
			return ErrInvalid
		}
		return result.Error
	})
}
