package sitecontrol

import (
	"context"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Delegation requires the exact action selected for this role. A wildcard or
// another operator's shared role must not turn the session into an operator.
func explicitAction(db *gorm.DB, role uint, path, method string) bool {
	if db == nil {
		return false
	}
	var count int64
	err := db.Table("casbin_rule").Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", "p", strconv.FormatUint(uint64(role), 10), "/site-control/"+path, method).Count(&count).Error
	return err == nil && count > 0
}

func businessActions(db *gorm.DB, role uint) map[string]bool {
	out := map[string]bool{}
	for _, action := range []string{"tenant", "assignment", "employee"} {
		out[action] = explicitAction(db, role, action, "POST")
	}
	return out
}

func delegatedManager(db *gorm.DB, role uint) bool {
	actions := businessActions(db, role)
	return explicitAction(db, role, "overview", "GET") && (actions["tenant"] || actions["assignment"] || actions["employee"])
}

func filterDelegatedMenus(menus []identity.SysMenu, role uint) []identity.SysMenu {
	out := make([]identity.SysMenu, 0, len(menus))
	for _, menu := range menus {
		if menu.Name == alertRootName {
			menu.Children = filterDelegatedMenus(menu.Children, role)
			if len(menu.Children) > 0 {
				out = append(out, menu)
			}
			continue
		}
		if operatorMenu(menu.Name) {
			if menu.Name == "site-control-manage" && delegatedManager(global.GVA_DB, role) || menu.Name == alertMenuName && explicitAction(global.GVA_DB, role, "alerts", "GET") {
				out = append(out, menu)
			}
			continue
		}
		if len(menu.Children) > 0 {
			menu.Children = filterDelegatedMenus(menu.Children, role)
		}
		out = append(out, menu)
	}
	return out
}

func (a API) businessActor(c *gin.Context, action string) (Actor, error) {
	actor, err := a.actor(c, false)
	if err != nil {
		return Actor{}, err
	}
	if a.admins.allows(actor.ID, actor.authorityID) {
		return actor, nil
	}
	if !explicitAction(a.service.DB, actor.authorityID, action, "POST") {
		return Actor{}, ErrDenied
	}
	return actor, nil
}

func (a API) alertViewer(c *gin.Context) (Actor, error) {
	actor, err := a.actor(c, false)
	if err != nil {
		return Actor{}, err
	}
	if a.admins.allows(actor.ID, actor.authorityID) || explicitAction(a.service.DB, actor.authorityID, "alerts", "GET") {
		return actor, nil
	}
	return Actor{}, ErrDenied
}

func (s Service) ownedTenant(ctx context.Context, actor uint, id string) error {
	var count int64
	err := s.DB.WithContext(ctx).Model(&Tenant{}).Where("id = ? AND created_by = ? AND created_by <> 0", id, actor).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrDenied
	}
	return nil
}

type delegatedSite struct {
	TenantID string `json:"tenantId"`
	Version  uint64 `json:"version"`
}

type delegatedOverview struct {
	Delegated   bool                 `json:"delegated"`
	Actions     map[string]bool      `json:"actions"`
	Tenants     []Tenant             `json:"tenants"`
	Sites       []delegatedSite      `json:"sites"`
	Engineers   []EngineerCandidate  `json:"engineers"`
	Assignments []CustomerAssignment `json:"assignments"`
	Employees   []EmployeeBasics     `json:"employees"`
}

func (s Service) delegatedOverview(ctx context.Context, actor Actor) (delegatedOverview, error) {
	data := delegatedOverview{Delegated: true, Actions: businessActions(s.DB, actor.authorityID), Tenants: []Tenant{}, Sites: []delegatedSite{}, Engineers: []EngineerCandidate{}, Assignments: []CustomerAssignment{}, Employees: []EmployeeBasics{}}
	db := s.DB.WithContext(ctx)
	own := db.Model(&Tenant{}).Select("id").Where("created_by = ? AND created_by <> 0", actor.ID)
	if err := db.Where("id IN (?)", own).Find(&data.Tenants).Error; err != nil {
		return data, err
	}
	if data.Actions["assignment"] {
		var err error
		data.Engineers, err = s.Engineers(ctx)
		if err != nil {
			return data, err
		}
		if err = db.Model(&Site{}).Select("tenant_id, version").Where("tenant_id IN (?)", own).Scan(&data.Sites).Error; err != nil {
			return data, err
		}
		if err = db.Where("tenant_id IN (?) AND active = ?", own, true).Find(&data.Assignments).Error; err != nil {
			return data, err
		}
	}
	if data.Actions["employee"] {
		if err := db.Model(&EmployeeOpening{}).Select("id, tenant_id, username, first_name, last_name, phone, email").Where("tenant_id IN (?) AND state = ?", own, openingReady).Scan(&data.Employees).Error; err != nil {
			return data, err
		}
	}
	return data, nil
}

func (a API) delegatedOverview(c *gin.Context) {
	actor, err := a.actor(c, false)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if !delegatedManager(a.service.DB, actor.authorityID) {
		writeResult(c, nil, ErrDenied)
		return
	}
	data, err := a.service.delegatedOverview(c.Request.Context(), actor)
	writeResult(c, data, err)
}
