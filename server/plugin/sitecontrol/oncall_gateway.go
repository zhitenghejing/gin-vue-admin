package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type callGateway struct {
	Provider string `json:"provider"`
	EntID    string `json:"entid"`
	PassID   string `json:"passid"`
	CallerID string `json:"callid"`

	TTSContent    string `json:"ttscontent,omitempty"`
	AllowHTTP     bool   `json:"allowHttp"`
	Endpoint      string `json:"endpoint"`
	Token         string `json:"token"`
	CallbackURL   string `json:"callbackUrl"`
	CallbackToken string `json:"callbackToken"`
	client        *http.Client
}

func loadCallGateway(path string) (*callGateway, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var g callGateway
	if json.Unmarshal(raw, &g) != nil {
		return nil, ErrInvalid
	}
	g.Endpoint = strings.TrimSpace(g.Endpoint)
	if g.Provider == call123 {
		// The server config can allow an additional HTTPS endpoint only.
		endpoint := &callGateway{Provider: call123, Endpoint: call123Endpoint(g.Endpoint), AllowHTTP: g.AllowHTTP}
		if err := endpoint.initTransport(); err != nil {
			return nil, err
		}
		return endpoint, nil
	}
	if g.Provider != "" {
		return nil, ErrInvalid
	}
	g.CallbackURL = strings.TrimSpace(g.CallbackURL)
	_, err = canonicalHTTPS(g.Endpoint)
	_, cbErr := canonicalHTTPS(g.CallbackURL)
	valid := regexp.MustCompile(`^[!-~]{32,256}$`)
	if err != nil || cbErr != nil || !valid.MatchString(g.Token) || !valid.MatchString(g.CallbackToken) || g.Token == g.CallbackToken {
		return nil, ErrInvalid
	}
	g.client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &g, nil
}

type callRequest struct {
	CSID           string `json:"-"`
	gateway        *callGateway
	final          bool
	Level          int    `json:"-"`
	AlertID        string `json:"alertId"`
	CallID         string `json:"callId"`
	Phone          string `json:"phone"`
	Message        string `json:"message"`
	CallbackURL    string `json:"callbackUrl"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	ConfirmKey     string `json:"confirmKey"`
}

func (g *callGateway) send(ctx context.Context, call callRequest) bool {
	body, err := json.Marshal(call)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.Endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.Token)
	req.Header.Set("Idempotency-Key", call.CallID)
	resp, err := g.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (row *alertMessage) saveCalls(tx *gorm.DB) error {
	return tx.Model(row).Select("CallStatus", "CallDue", "Calls").Updates(row).Error
}

// Reserve a complete level atomically. A second worker cannot issue the
// same level, and even the first reply sees every in-flight destination.
func (s Service) claimCalls(ctx context.Context, id string, now time.Time) ([]callRequest, error) {
	var requests []callRequest
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row alertMessage
		result := lock(tx).Where("id = ? AND call_due <= ?", id, now).Limit(1).Find(&row)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		p, err := findPolicy(tx, row.TenantID)
		if err != nil {
			return err
		}
		if row.RecoveredAt != nil || row.HandledAt != nil || !p.Enabled || row.CallVersion != p.Version || row.CallMode != p.Mode || !s.gatewayAvailable(p) {
			return stopOnCall(tx.Where("id = ?", id))
		}
		var contacts []onCallContact
		timeout := time.Duration(p.TimeoutSeconds) * time.Second
		if p.Mode != "" {
			if p.AfterHours == nil || p.AfterHours.normalizeContacts() != nil || len(p.AfterHours.Contacts) == 0 {
				return stopOnCall(tx.Where("id = ?", id))
			}
			contacts = p.AfterHours.Contacts
			timeout = call123Timeout
		} else {
			if row.CallShift < 0 || row.CallShift >= len(p.Shifts) {
				return stopOnCall(tx.Where("id = ?", id))
			}
			contacts = p.Shifts[row.CallShift].Contacts
		}
		if row.CallStatus == "waiting" && len(row.Calls) > 0 {
			if p.Mode != "" {
				// Receipts are closed separately, including after process restarts.
				if slices.ContainsFunc(row.Calls, func(c onCallAttempt) bool { return c.CSID != "" && c.Result == "calling" }) {
					return nil
				}
				// Lost response (e.g. process restart). Do not re-dial or skip a person.
				for i := range row.Calls {
					if row.Calls[i].Result == "calling" {
						row.Calls[i].Result = "unknown"
						row.Calls[i].UpdatedAt = now
					}
				}
				row.CallStatus, row.CallDue = "unknown", nil
				return row.saveCalls(tx)
			}
			last := &row.Calls[len(row.Calls)-1]
			last.Result, last.UpdatedAt = "timeout", now
		}
		switch {
		case len(row.Calls) >= len(contacts):
			row.CallStatus, row.CallDue = "exhausted", nil
		// Preserve the stale initial-alarm guard. A durable timeout on a
		// previously started Call123 incident still owes the next level.
		case now.Sub(*row.CallDue) > 15*time.Minute && !(p.Mode == call123 && row.CallStatus == "pending" && len(row.Calls) > 0):
			row.CallStatus, row.CallDue = "expired", nil
		default:
			start := len(row.Calls)
			end := start + 1
			if p.Mode != "" {
				end = levelEnd(contacts, start)
			}
			skipped := map[int]bool{}
			for i, contact := range contacts[start:end] {
				if contact.EngineerID != 0 || contact.EmployeeID != "" {
					if _, err := contactAccount(tx, row.TenantID, contact); err != nil {
						if err != ErrDenied && err != ErrInvalid {
							return err
						}
						if p.Mode == call123 {
							skipped[i] = true
							continue
						}
						row.CallStatus, row.CallDue = "contact_inactive", nil
						return row.saveCalls(tx)
					}
				}
				if !onCallPhone.MatchString(contact.Phone) {
					return stopOnCall(tx.Where("id = ?", id))
				}
			}
			gateway, err := s.gatewayFor(p)
			if err != nil {
				row.CallStatus, row.CallDue = "unavailable", nil
				return row.saveCalls(tx)
			}
			for i, contact := range contacts[start:end] {
				if skipped[i] {
					row.Calls = append(row.Calls, onCallAttempt{Level: contact.Level, Name: contact.Name, Result: "contact_inactive", StartedAt: now, UpdatedAt: now})
					continue
				}
				request := row.reservePhone(contact, now, timeout)
				request.final = end == len(contacts)
				if p.Mode == call123 {
					plan, err := resolveDial(tx, contact.Phone, contact.DialMode)
					if err != nil {
						return err
					}
					request.Phone = plan.Destination
					receipt := callReceipt{TenantID: row.TenantID, AlertID: id, CallID: request.CallID, EngineerID: contact.EngineerID, EmployeeID: contact.EmployeeID, LastLevel: request.final}
					if err := receipt.sealDestination(plan.Destination); err != nil {
						return err
					}
					if err := receipt.reserve(tx, now); err != nil {
						return err
					}
					request.CSID = receipt.CSID
					attempt := &row.Calls[len(row.Calls)-1]
					attempt.CSID, attempt.Deadline = receipt.CSID, row.CallDue
					attempt.DialArea, attempt.DialMode, attempt.Prefixed = plan.Area, plan.Mode, plan.Prefixed
				}
				request.gateway = gateway
				request.CallbackURL = gateway.CallbackURL
				request.TimeoutSeconds = p.TimeoutSeconds
				request.Message = row.CustomerName + "，" + row.RuleName + "。请按 1 确认接单。"
				requests = append(requests, request)
			}
			if len(requests) == 0 {
				row.CallStatus, row.CallDue = "pending", &now
				if end == len(contacts) {
					row.CallStatus, row.CallDue = "contact_inactive", nil
				}
			}
		}
		return row.saveCalls(tx)
	})
	if err != nil {
		return nil, err
	}
	return requests, nil
}

type callEvent struct {
	AlertID string `json:"alertId"`
	CallID  string `json:"callId"`
	Event   string `json:"event"`
	Digit   string `json:"digit"`
}

func (s Service) callResult(ctx context.Context, input callEvent, now time.Time) error {
	if !idOK(input.AlertID) || !idOK(input.CallID) {
		return ErrInvalid
	}
	switch input.Event {
	case "answered", "busy", "no_answer", "failed", "hangup":
	case "dtmf":
		if input.Digit != "1" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row alertMessage
		result := lock(tx).Where("id = ? AND call_status = ?", input.AlertID, "waiting").Limit(1).Find(&row)
		if result.Error != nil || row.CallMode != "" || len(row.Calls) == 0 || row.CallDue == nil || !now.Before(*row.CallDue) {
			return result.Error
		}
		last := &row.Calls[len(row.Calls)-1]
		if last.CallID != input.CallID || last.Result == input.Event {
			return nil
		}
		last.Result, last.UpdatedAt = input.Event, now
		switch input.Event {
		case "dtmf":
			last.Result = "confirmed"
			row.CallStatus, row.CallDue = "confirmed", nil
		case "answered": // Only a keypad confirmation stops escalation.
		default:
			row.CallStatus, row.CallDue = "pending", &now
		}
		return row.saveCalls(tx)
	})
}

func (s Service) dispatchCall(ctx context.Context, id string) error {
	calls, err := s.claimCalls(ctx, id, time.Now().UTC())
	if err != nil || len(calls) == 0 {
		return err
	}
	call := calls[0]
	if call.gateway.provider() != "" {
		type reply struct {
			index  int
			result string
		}
		replies := make(chan reply, len(calls))
		for i, request := range calls {
			go func() {
				replies <- reply{i, request.gateway.sendRound(ctx, request)}
			}()
		}
		// Do not wait for a telephone answer in an HTTP worker.
		var failures []error
		for range calls {
			r := <-replies
			if err := s.recordSubmission(context.WithoutCancel(ctx), calls[r.index], r.result, time.Now().UTC()); err != nil {
				failures = append(failures, err)
			}
		}
		return errors.Join(failures...)
	}
	if !call.gateway.send(ctx, call) {
		return s.callResult(ctx, callEvent{AlertID: id, CallID: call.CallID, Event: "failed"}, time.Now().UTC())
	}
	return nil
}

func (s Service) startOnCall() {
	go func() {
		slots := make(chan struct{}, 8)
		for range time.Tick(time.Second) {
			if err := s.expireReceipts(context.Background(), time.Now().UTC()); err != nil {
				zap.L().Error("on-call expiry failed")
			}
			available := cap(slots) - len(slots)
			if available == 0 {
				continue
			}
			var ids []string
			if err := s.DB.Model(&alertMessage{}).Where("call_due <= ?", time.Now().UTC()).Order("call_due, id").Limit(available).Pluck("id", &ids).Error; err != nil {
				zap.L().Error("on-call queue query failed")
				continue
			}
			for _, id := range ids {
				slots <- struct{}{}
				go func() {
					defer func() { <-slots }()
					if s.dispatchCall(context.Background(), id) != nil {
						zap.L().Error("on-call dispatch state update failed", zap.String("alertId", id))
					}
				}()
			}
		}
	}()
}
