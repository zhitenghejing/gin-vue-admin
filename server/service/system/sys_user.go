package system

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common"
	systemReq "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

//@author: [piexlmax](https://github.com/piexlmax)
//@function: Register
//@description: 用户注册
//@param: u model.SysUser
//@return: userInter system.SysUser, err error

type UserService struct{}

var UserServiceApp = new(UserService)

func (userService *UserService) Register(ctx context.Context, u system.SysUser, options ManagedAdminOptions) (userInter system.SysUser, err error) {
	if identityEnabled() {
		r, e := (&IdentityService{}).Runtime()
		if e != nil {
			return u, e
		}
		return r.CreateManagedAdmin(ctx, u, options)
	}
	var user system.SysUser
	if !errors.Is(global.GVA_DB.Where("username = ?", u.Username).First(&user).Error, gorm.ErrRecordNotFound) { // 判断用户名是否注册
		return userInter, errors.New("用户名已注册")
	}
	// 否则 附加uuid 密码hash加密 注册
	u.Password = utils.BcryptHash(u.Password)
	u.UUID = uuid.New()
	err = global.GVA_DB.Create(&u).Error
	return u, err
}

//@author: [piexlmax](https://github.com/piexlmax)
//@author: [SliverHorn](https://github.com/SliverHorn)
//@function: Login
//@description: 用户登录
//@param: u *model.SysUser
//@return: err error, userInter *model.SysUser

func (userService *UserService) Login(u *system.SysUser) (userInter *system.SysUser, err error) {
	if nil == global.GVA_DB {
		return nil, fmt.Errorf("db not init")
	}

	var user system.SysUser
	err = global.GVA_DB.Where("username = ?", u.Username).Preload("Authorities").Preload("Authority").First(&user).Error
	if err == nil {
		if ok := utils.BcryptCheck(u.Password, user.Password); !ok {
			return nil, errors.New("密码错误")
		}
		MenuServiceApp.UserAuthorityDefaultRouter(&user)
	}
	return &user, err
}

// EnabledLocalUser loads a regular GVA user explicitly selected for local authentication.
func (userService *UserService) EnabledLocalUser(db *gorm.DB, id uuid.UUID) (system.SysUser, error) {
	var user system.SysUser
	if id == uuid.Nil {
		return user, ErrIdentityDenied
	}
	err := db.Select("id", "uuid", "username", "nick_name", "password").First(&user, "uuid = ? AND enable = ?", id, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = ErrIdentityDenied
	}
	return user, err
}

// AuthenticateLocalUser validates credentials against the selected user's GVA password.
func (userService *UserService) AuthenticateLocalUser(db *gorm.DB, id uuid.UUID, username, password string) (system.SysUser, error) {
	user, err := userService.EnabledLocalUser(db, id)
	if err == nil && (!utils.BcryptCheck(password, user.Password) || username != user.Username) {
		err = ErrIdentityDenied
	}
	return user, err
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: ChangePassword
//@description: 修改用户密码
//@param: u *model.SysUser, newPassword string
//@return: err error

func (userService *UserService) ChangePassword(u *system.SysUser, newPassword string) (err error) {
	var user system.SysUser
	err = global.GVA_DB.Select("id, password").Where("id = ?", u.ID).First(&user).Error
	if err != nil {
		return err
	}
	if ok := utils.BcryptCheck(u.Password, user.Password); !ok {
		return errors.New("原密码错误")
	}
	pwd := utils.BcryptHash(newPassword)
	err = global.GVA_DB.Model(&user).Update("password", pwd).Error
	return err
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: GetUserInfoList
//@description: 分页获取数据
//@param: info request.PageInfo
//@return: err error, list interface{}, total int64

func (userService *UserService) GetUserInfoList(info systemReq.GetUserList) (list []system.SysUser, total int64, err error) {
	limit := info.PageSize
	offset := info.PageSize * (info.Page - 1)
	db := global.GVA_DB.Model(&system.SysUser{})
	var userList []system.SysUser

	if info.NickName != "" {
		db = db.Where("nick_name LIKE ?", "%"+info.NickName+"%")
	}
	if info.Phone != "" {
		db = db.Where("phone LIKE ?", "%"+info.Phone+"%")
	}
	if info.Username != "" {
		db = db.Where("username LIKE ?", "%"+info.Username+"%")
	}
	if info.Email != "" {
		db = db.Where("email LIKE ?", "%"+info.Email+"%")
	}

	err = db.Count(&total).Error
	if err != nil {
		return
	}

	orderStr := "id desc"
	if info.OrderKey != "" {
		allowedOrders := map[string]bool{
			"id":        true,
			"username":  true,
			"nick_name": true,
			"phone":     true,
			"email":     true,
		}
		if allowedOrders[info.OrderKey] {
			orderStr = info.OrderKey
			if info.Desc {
				orderStr = info.OrderKey + " desc"
			}
		}
	}

	err = db.Limit(limit).Offset(offset).Order(orderStr).Preload("Authorities").Preload("Authority").Find(&userList).Error
	return userList, total, err
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: SetUserAuthority
//@description: 设置一个用户的权限
//@param: uuid uuid.UUID, authorityId string
//@return: err error

func (userService *UserService) SetUserAuthority(id uint, authorityId uint) (err error) {

	assignErr := global.GVA_DB.Where("sys_user_id = ? AND sys_authority_authority_id = ?", id, authorityId).First(&system.SysUserAuthority{}).Error
	if errors.Is(assignErr, gorm.ErrRecordNotFound) {
		return errors.New("该用户无此角色")
	}

	var authority system.SysAuthority
	err = global.GVA_DB.Where("authority_id = ?", authorityId).First(&authority).Error
	if err != nil {
		return err
	}
	var authorityMenu []system.SysAuthorityMenu
	var authorityMenuIDs []string
	err = global.GVA_DB.Where("sys_authority_authority_id = ?", authorityId).Find(&authorityMenu).Error
	if err != nil {
		return err
	}

	for i := range authorityMenu {
		authorityMenuIDs = append(authorityMenuIDs, authorityMenu[i].MenuId)
	}

	var authorityMenus []system.SysBaseMenu
	err = global.GVA_DB.Preload("Parameters").Where("id in (?)", authorityMenuIDs).Find(&authorityMenus).Error
	if err != nil {
		return err
	}
	hasMenu := false
	for i := range authorityMenus {
		if authorityMenus[i].Name == authority.DefaultRouter {
			hasMenu = true
			break
		}
	}
	if !hasMenu {
		return errors.New("找不到默认路由,无法切换本角色")
	}

	err = global.GVA_DB.Model(&system.SysUser{}).Where("id = ?", id).Update("authority_id", authorityId).Error
	return err
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: SetUserAuthorities
//@description: 设置一个用户的权限
//@param: id uint, authorityIds []string
//@return: err error

func (userService *UserService) SetUserAuthorities(adminAuthorityID, id uint, authorityIds []uint) (err error) {
	if len(authorityIds) == 0 {
		return errors.New("请选择用户角色")
	}
	return global.GVA_DB.Transaction(func(tx *gorm.DB) error {
		var user system.SysUser
		TxErr := tx.Where("id = ?", id).First(&user).Error
		if TxErr != nil {
			global.GVA_LOG.Debug(TxErr.Error())
			return errors.New("查询用户数据失败")
		}
		scope, err := userService.DelegatedUserRoles(tx, adminAuthorityID)
		if err != nil {
			return err
		}
		if scope != nil {
			if err := tx.Model(&user).Association("Authorities").Find(&user.Authorities); err != nil {
				return err
			}
			if !UserRolesInScope(scope, user) {
				return errors.New("无权管理该用户的中控角色")
			}
			for _, role := range authorityIds {
				if _, ok := scope[role]; !ok {
					return errors.New("无权分配该中控角色")
				}
			}
		}
		TxErr = tx.Delete(&[]system.SysUserAuthority{}, "sys_user_id = ?", id).Error
		if TxErr != nil {
			return TxErr
		}
		var useAuthority []system.SysUserAuthority
		for _, v := range authorityIds {
			e := AuthorityServiceApp.CheckAuthorityIDAuth(adminAuthorityID, v)
			if e != nil {
				return e
			}
			useAuthority = append(useAuthority, system.SysUserAuthority{
				SysUserId: id, SysAuthorityAuthorityId: v,
			})
		}
		TxErr = tx.Create(&useAuthority).Error
		if TxErr != nil {
			return TxErr
		}
		TxErr = tx.Model(&user).Update("authority_id", authorityIds[0]).Error
		if TxErr != nil {
			return TxErr
		}
		// 返回 nil 提交事务
		return nil
	})
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: DeleteUser
//@description: 删除用户
//@param: id float64
//@return: err error

func (userService *UserService) DeleteUser(actor uint, id int) (err error) {
	if identityEnabled() {
		r, e := (&IdentityService{}).Runtime()
		if e != nil {
			return e
		}
		return r.DeleteManagedAdmin(context.Background(), actor, uint(id))
	}
	return global.GVA_DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", id).Delete(&system.SysUser{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&[]system.SysUserAuthority{}, "sys_user_id = ?", id).Error; err != nil {
			return err
		}
		return nil
	})
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: SetUserInfo
//@description: 设置用户信息
//@param: reqUser model.SysUser
//@return: err error, user model.SysUser

func (userService *UserService) SetUserInfo(actor uint, req system.SysUser) error {
	if identityEnabled() {
		r, e := (&IdentityService{}).Runtime()
		if e != nil {
			return e
		}
		return r.UpdateManagedAdmin(context.Background(), actor, req)
	}
	return global.GVA_DB.Model(&system.SysUser{}).
		Select("updated_at", "nick_name", "header_img", "phone", "email", "enable").
		Where("id=?", req.ID).
		Updates(map[string]interface{}{
			"updated_at": time.Now(),
			"nick_name":  req.NickName,
			"header_img": req.HeaderImg,
			"phone":      req.Phone,
			"email":      req.Email,
			"enable":     req.Enable,
		}).Error
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: SetSelfInfo
//@description: 设置用户信息
//@param: reqUser model.SysUser
//@return: err error, user model.SysUser

func (userService *UserService) SetSelfInfo(req system.SysUser) error {
	if identityEnabled() {
		if req.NickName != "" || req.Email != "" || req.Enable != 0 {
			return errors.New("身份资料请通过统一身份中心修改")
		}
		updates := map[string]any{}
		if req.HeaderImg != "" {
			updates["header_img"] = req.HeaderImg
		}
		if req.Phone != "" {
			updates["phone"] = req.Phone
		}
		return global.GVA_DB.Model(&system.SysUser{}).Where("id = ?", req.ID).Updates(updates).Error
	}
	return global.GVA_DB.Model(&system.SysUser{}).
		Where("id=?", req.ID).
		Updates(req).Error
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: SetSelfSetting
//@description: 设置用户配置
//@param: req datatypes.JSON, uid uint
//@return: err error

func (userService *UserService) SetSelfSetting(req common.JSONMap, uid uint) error {
	return global.GVA_DB.Model(&system.SysUser{}).Where("id = ?", uid).Update("origin_setting", req).Error
}

//@author: [piexlmax](https://github.com/piexlmax)
//@author: [SliverHorn](https://github.com/SliverHorn)
//@function: GetUserInfo
//@description: 获取用户信息
//@param: uuid uuid.UUID
//@return: err error, user system.SysUser

func (userService *UserService) GetUserInfo(uuid uuid.UUID) (user system.SysUser, err error) {
	var reqUser system.SysUser
	err = global.GVA_DB.Preload("Authorities").Preload("Authority").First(&reqUser, "uuid = ?", uuid).Error
	if err != nil {
		return reqUser, err
	}
	MenuServiceApp.UserAuthorityDefaultRouter(&reqUser)
	return reqUser, err
}

//@author: [SliverHorn](https://github.com/SliverHorn)
//@function: FindUserById
//@description: 通过id获取用户信息
//@param: id int
//@return: err error, user *model.SysUser

func (userService *UserService) FindUserById(id int) (user *system.SysUser, err error) {
	var u system.SysUser
	err = global.GVA_DB.Preload("Authorities").Where("id = ?", id).First(&u).Error
	return &u, err
}

//@author: [SliverHorn](https://github.com/SliverHorn)
//@function: FindUserByUuid
//@description: 通过uuid获取用户信息
//@param: uuid string
//@return: err error, user *model.SysUser

func (userService *UserService) FindUserByUuid(uuid string) (user *system.SysUser, err error) {
	var u system.SysUser
	if err = global.GVA_DB.Where("uuid = ?", uuid).First(&u).Error; err != nil {
		return &u, errors.New("用户不存在")
	}
	return &u, nil
}

//@author: [piexlmax](https://github.com/piexlmax)
//@function: ResetPassword
//@description: 修改用户密码
//@param: ID uint
//@return: err error

func (userService *UserService) ResetPassword(ID uint, password string) (err error) {
	err = global.GVA_DB.Model(&system.SysUser{}).Where("id = ?", ID).Update("password", utils.BcryptHash(password)).Error
	return err
}

// CheckManagedUserRoles applies the configured role scope to every role of a target.
func (userService *UserService) CheckManagedUserRoles(actorRole uint, user system.SysUser) error {
	if user.AuthorityId == 0 {
		return errors.New("目标用户角色无效")
	}
	roles := append([]system.SysAuthority{}, user.Authorities...)
	roles = append(roles, system.SysAuthority{AuthorityId: user.AuthorityId})
	for _, role := range roles {
		if err := AuthorityServiceApp.CheckAuthorityIDAuth(actorRole, role.AuthorityId); err != nil {
			return err
		}
	}
	return nil
}

// DelegatedUserRoles limits company accounts to subordinate roles even when
// strict mode is disabled for the rest of the console. A nil map means that
// the standard authority policy applies. An empty map grants no role.
func (userService *UserService) DelegatedUserRoles(db *gorm.DB, actorRole uint) (map[uint]string, error) {
	cfg := global.GVA_CONFIG.Identity
	if !cfg.Enabled || !cfg.RequireCompanyAdmission || actorRole == system.SuperAdminAuthorityID {
		return nil, nil
	}
	var roles []system.SysAuthority
	if err := db.Select("authority_id", "authority_name", "parent_id").Where("deleted_at IS NULL").Find(&roles).Error; err != nil {
		return nil, err
	}
	children := make(map[uint][]system.SysAuthority)
	found := false
	for _, role := range roles {
		if role.AuthorityId == actorRole {
			found = true
		} else if role.ParentId != nil && role.AuthorityId != system.SuperAdminAuthorityID {
			children[*role.ParentId] = append(children[*role.ParentId], role)
		}
	}
	if actorRole == 0 || !found {
		return nil, errors.New("当前角色不可用")
	}
	allowed := make(map[uint]string)
	queue := children[actorRole]
	for len(queue) > 0 {
		role := queue[0]
		queue = queue[1:]
		allowed[role.AuthorityId] = role.AuthorityName
		queue = append(queue, children[role.AuthorityId]...)
	}
	return allowed, nil
}

func UserRolesInScope(scope map[uint]string, user system.SysUser) bool {
	if _, ok := scope[user.AuthorityId]; !ok {
		return false
	}
	for _, role := range user.Authorities {
		if _, ok := scope[role.AuthorityId]; !ok {
			return false
		}
	}
	return true
}
