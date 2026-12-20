package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type callGateway struct {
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

// Only one worker can reserve the next number. Commit the attempt and deadline
// before doing network I/O so callbacks can race safely with the HTTP response.
func (s Service) claimCall(ctx context.Context, id string, now time.Time) (callRequest, error) {
	var request callRequest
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
		if row.RecoveredAt != nil || row.HandledAt != nil || !p.Enabled || row.CallVersion != p.Version || row.CallShift < 0 || row.CallShift >= len(p.Shifts) {
			return stopOnCall(tx.Where("id = ?", id))
		}
		if row.CallStatus == "waiting" && len(row.Calls) > 0 {
			last := &row.Calls[len(row.Calls)-1]
			last.Result, last.UpdatedAt = "timeout", now
		}
		contacts := p.Shifts[row.CallShift].Contacts
		switch {
		case len(row.Calls) >= len(contacts):
			row.CallStatus, row.CallDue = "exhausted", nil
		case now.Sub(*row.CallDue) > 15*time.Minute:
			row.CallStatus, row.CallDue = "expired", nil
		default:
			contact := contacts[len(row.Calls)]
			if !onCallPhone.MatchString(contact.Phone) {
				return stopOnCall(tx.Where("id = ?", id))
			}
			callID := uuid.NewString()
			row.Calls = append(row.Calls, onCallAttempt{
				CallID: callID, Name: contact.Name, MaskedPhone: "****" + contact.Phone[len(contact.Phone)-4:],
				StartedAt: now, UpdatedAt: now, Result: "calling",
			})
			deadline := now.Add(time.Duration(p.TimeoutSeconds) * time.Second)
			row.CallStatus, row.CallDue = "waiting", &deadline
			request = callRequest{AlertID: id, CallID: callID, Phone: contact.Phone, CallbackURL: s.onCall.CallbackURL,
				TimeoutSeconds: p.TimeoutSeconds, ConfirmKey: "1", Message: row.CustomerName + "，" + row.RuleName + "。请按 1 确认接单。"}
		}
		return row.saveCalls(tx)
	})
	return request, err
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
		if result.Error != nil || len(row.Calls) == 0 || row.CallDue == nil || !now.Before(*row.CallDue) {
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
	call, err := s.claimCall(ctx, id, time.Now().UTC())
	if err != nil || call.CallID == "" {
		return err
	}
	if !s.onCall.send(ctx, call) {
		return s.callResult(ctx, callEvent{AlertID: id, CallID: call.CallID, Event: "failed"}, time.Now().UTC())
	}
	return nil
}

func (s Service) startOnCall() {
	if s.onCall == nil {
		return
	}
	go func() {
		slots := make(chan struct{}, 8)
		for range time.Tick(2 * time.Second) {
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
