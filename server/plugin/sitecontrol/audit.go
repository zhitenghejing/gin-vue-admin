package sitecontrol

import (
	"context"
	"time"
)

func (s Service) AuditRows(ctx context.Context, filter AuditQuery) ([]Audit, int64, error) {
	db := s.DB.WithContext(ctx)
	query := db.Model(&Audit{})
	for _, id := range []string{filter.TenantID, filter.SiteID, filter.PersonID} {
		if id != "" && !idOK(id) {
			return nil, 0, ErrInvalid
		}
	}
	if filter.TenantID != "" {
		query = query.Where("tenant_id = ? OR site_id IN (?) OR person_id IN (?)", filter.TenantID,
			db.Model(&Site{}).Select("id").Where("tenant_id = ?", filter.TenantID),
			db.Model(&Person{}).Select("id").Where("tenant_id = ?", filter.TenantID))
	}
	if filter.SiteID != "" {
		query = query.Where("site_id = ?", filter.SiteID)
	}
	if filter.PersonID != "" {
		query = query.Where("person_id = ?", filter.PersonID)
	}
	var from, to time.Time
	if filter.From != "" {
		parsed, err := time.Parse(time.RFC3339, filter.From)
		if err != nil {
			return nil, 0, ErrInvalid
		}
		from = parsed.UTC()
		query = query.Where("at >= ?", from)
	}
	if filter.To != "" {
		parsed, err := time.Parse(time.RFC3339, filter.To)
		if err != nil {
			return nil, 0, ErrInvalid
		}
		to = parsed.UTC()
		if !from.IsZero() && !from.Before(to) {
			return nil, 0, ErrInvalid
		}
		query = query.Where("at < ?", to)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []Audit{}
	err := query.Order("at desc, id desc").Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).Find(&rows).Error
	return rows, total, err
}
