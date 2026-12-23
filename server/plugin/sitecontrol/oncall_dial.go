package sitecontrol

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// A manual test has its own durable receipt and never enters the incident
// queue. The unmasked destination and credentials only live in the worker.
type testDial struct {
	DialArea    string     `json:"dialArea,omitempty" gorm:"size:48"`
	DialMode    string     `json:"dialMode,omitempty" gorm:"size:8"`
	Prefixed    bool       `json:"prefixed"`
	CSID        string     `json:"csid,omitempty" gorm:"column:csid;size:20"`
	Submit      string     `json:"submit,omitempty" gorm:"size:20"`
	ID          string     `json:"id" gorm:"size:36;primaryKey"`
	TenantID    string     `json:"tenantId" gorm:"size:36;index:tenant_test_started"`
	ActorID     uint       `json:"-"`
	MaskedPhone string     `json:"maskedPhone" gorm:"size:24"`
	Result      string     `json:"result" gorm:"size:16"`
	StartedAt   time.Time  `json:"startedAt" gorm:"index:tenant_test_started"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

func (testDial) TableName() string { return "site_control_test_dials" }

type policyRef struct {
	TenantID string `json:"tenantId"`
	Version  uint   `json:"version"`
}

func (s Service) deletePolicy(ctx context.Context, actor uint, input policyRef) error {
	if !idOK(input.TenantID) || input.Version == 0 {
		return ErrInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&Tenant{}, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		deleted := tx.Where("tenant_id = ? AND version = ?", input.TenantID, input.Version).Delete(&onCallPolicy{})
		if deleted.Error != nil {
			return deleted.Error
		}
		if deleted.RowsAffected != 1 {
			return ErrConflict
		}
		if err := stopOnCall(tx.Where("tenant_id = ?", input.TenantID)); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: input.TenantID, Action: "alert.oncall.delete"})
	})
}

type testDialInput struct {
	DialMode            string `json:"dialMode,omitempty"`
	ExpectedDestination string `json:"expectedDestination,omitempty"`
	policyRef
	RequestID       string           `json:"requestId"`
	Phone           string           `json:"phone"`
	ConfirmRealCall bool             `json:"confirmRealCall"`
	Gateway         *customerGateway `json:"gateway,omitempty"`
	GatewayPassword string           `json:"gatewayPassword,omitempty"`
}

func (s Service) testGateway(input testDialInput, p onCallPolicy) (*callGateway, error) {
	if input.Gateway == nil {
		return nil, fmt.Errorf("%w，请填写客户电话接口", ErrInvalid)
	}
	if !s.validGateway(*input.Gateway) {
		return nil, fmt.Errorf("%w，请检查客户电话接口参数，回调地址须为公网 HTTPS", ErrInvalid)
	}
	password := input.GatewayPassword
	if password == "" && p.Gateway == nil && p.Version != 0 && p.AfterHours != nil {
		seed, err := s.prefillGateway(input.Gateway)
		if err != nil {
			return nil, err
		}
		if seed != nil {
			password = seed.Password
		}
	}
	if password == "" {
		if p.Gateway == nil || p.Gateway.Endpoint != input.Gateway.Endpoint || p.Gateway.EntID != input.Gateway.EntID || !s.gatewayAvailable(p) {
			return nil, fmt.Errorf("%w，接口已变更，请重新输入口令", ErrInvalid)
		}
		var err error
		password, err = p.openPass()
		if err != nil {
			return nil, err
		}
	}
	return s.customerCall123(*input.Gateway, password)
}

func (s Service) dialTest(ctx context.Context, actor uint, input testDialInput) (testDial, error) {
	var item testDial
	phone := strings.TrimSpace(input.Phone)
	if !input.ConfirmRealCall || !idOK(input.RequestID) || !idOK(input.TenantID) || !onCallPhone.MatchString(phone) {
		return item, ErrInvalid
	}
	var gateway *callGateway
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&Tenant{}, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		result := tx.Where("id = ? AND tenant_id = ? AND actor_id = ?", input.RequestID, input.TenantID, actor).Limit(1).Find(&item)
		if result.Error != nil || result.RowsAffected != 0 {
			return result.Error
		}
		p, err := findPolicy(tx, input.TenantID)
		if err != nil {
			return err
		}
		if p.Version != input.Version {
			return ErrConflict
		}
		plan, err := resolveDial(tx, phone, input.DialMode)
		if err != nil {
			return err
		}
		if input.ExpectedDestination != "" && input.ExpectedDestination != plan.Destination {
			return fmt.Errorf("%w，实际拨号已变化，请重新核对号码", ErrConflict)
		}
		phone = plan.Destination
		gateway, err = s.testGateway(input, p)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		var count int64
		if err := tx.Model(&testDial{}).Where("tenant_id = ? AND result = ? AND started_at > ?", input.TenantID, "calling", now.Add(-call123Timeout)).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("%w，该客户已有测试拨号进行中，请等待回执", ErrInvalid)
		}
		receipt := callReceipt{TenantID: input.TenantID, CallID: input.RequestID}
		if err := receipt.reserve(tx, now); err != nil {
			return err
		}
		item = testDial{DialArea: plan.Area, DialMode: plan.Mode, Prefixed: plan.Prefixed, CSID: receipt.CSID, ID: input.RequestID, TenantID: input.TenantID, ActorID: actor, StartedAt: now, MaskedPhone: "****" + phone[len(phone)-4:], Result: "calling"}
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: item.TenantID, Action: "alert.oncall.test", RequestID: item.ID})
	})
	if err != nil {
		return testDial{}, err
	}
	if gateway != nil {
		go s.runTestDial(gateway, callRequest{CSID: item.CSID, CallID: item.ID, Phone: phone})
	}
	return item, nil
}

func (s Service) runTestDial(g *callGateway, call callRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), call123Timeout)
	defer cancel()
	result := g.sendRound(ctx, call)
	if err := s.recordSubmission(context.Background(), call, result, time.Now().UTC()); err != nil {
		zap.L().Error("test dial receipt update failed", zap.String("id", call.CallID))
	}
}

func (s Service) testDials(ctx context.Context, tenant string) ([]testDial, error) {
	if !idOK(tenant) {
		return nil, ErrInvalid
	}
	var history []testDial
	err := s.DB.WithContext(ctx).Where("tenant_id = ?", tenant).Order("started_at DESC").Limit(10).Find(&history).Error
	for i := range history {
		if history[i].CSID == "" && history[i].Result == "calling" && time.Since(history[i].StartedAt) > call123Timeout {
			history[i].Result = "unknown"
		}
	}
	return history, err
}
