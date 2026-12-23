package sitecontrol

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math/big"
	"net/url"
	"regexp"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	call123Timeout   = 5 * time.Minute
	callbackBasePath = "/oncall123/callback/"
	callbackPath     = callbackBasePath + "companyPhone!notice.act"
)

// Call123 uses the supplied URL verbatim, adding only the receipt query.
func defaultCall123CallbackURL() string {
	if origin := alertPublicOrigin(); origin != "" {
		return origin + callbackPath
	}
	return ""
}

var (
	errReceiptExpired = errors.New("callback expired")
	// In-flight calls from before the upgrade still use 15 decimal digits.
	receiptID = regexp.MustCompile(`^([0-9]{14}[A-Z]{6}|[1-9][0-9]{14})$`)
)

// Status is the supplier result, independent of the HTTP submission.
// Unix nanoseconds preserve the exact acceptance boundary on all DBs.
type callReceipt struct {
	SealedDestination string `gorm:"type:text" json:"-"`
	CSID              string `gorm:"column:csid;size:20;primaryKey"`
	TenantID          string `gorm:"size:36;index:receipt_tenant"`
	AlertID           string `gorm:"size:36"`
	CallID            string `gorm:"size:36"`
	EngineerID        uint
	EmployeeID        string `gorm:"size:36"`
	LastLevel         bool
	CreatedNS         int64
	DeadlineNS        int64  `gorm:"index:due_receipt,priority:2"`
	Status            string `gorm:"size:16;index:due_receipt,priority:1"`
	Answer            string `gorm:"size:16"`
	FinishedNS        int64
	Submit            string `gorm:"size:20"`
	SubmittedNS       int64
}

func (callReceipt) TableName() string { return "site_control_call_receipts" }

func (r *callReceipt) reserve(tx *gorm.DB, now time.Time) error {
	return r.reserveWithRandom(tx, now, rand.Reader)
}

func (r *callReceipt) reserveWithRandom(tx *gorm.DB, now time.Time, source io.Reader) error {
	prefix := now.In(beijing).Format("20060102150405")
	candidate := *r
	candidate.CreatedNS, candidate.DeadlineNS, candidate.Status = now.UnixNano(), now.Add(call123Timeout).UnixNano(), "calling"
	// Reserve atomically before dispatch. Retry only a CSID collision, never a dial.
	for range 6 {
		var suffix [6]byte
		for i := range suffix {
			n, err := rand.Int(source, big.NewInt(26))
			if err != nil {
				return err
			}
			suffix[i] = 'A' + byte(n.Int64())
		}
		candidate.CSID = prefix + string(suffix[:])
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		// MySQL with clientFoundRows can report an unchanged duplicate as one row.
		if tx.Dialector.Name() == "mysql" {
			var saved callReceipt
			if err := lock(tx).Select("call_id").Where("csid = ?", candidate.CSID).Take(&saved).Error; err != nil {
				return err
			}
			if saved.CallID != candidate.CallID {
				continue
			}
		}
		*r = candidate
		return nil
	}
	return errors.New("Call123: could not reserve a unique csid after 6 attempts")
}

func normalizeAnswer(raw string) string {
	switch raw {
	case "Yes", "No":
		return raw
	case "Answer_Fail":
		return "answer_fail"
	}
	return ""
}

// An empty answer is reserved for the internal expiry worker. It is never
// accepted from the public endpoint. A rejection must NOT roll back expiry.
func (s Service) finishReceipt(ctx context.Context, id, raw string, at time.Time) error {
	status := normalizeAnswer(raw)
	at = at.UTC()
	if !receiptID.MatchString(id) || (raw != "" && status == "") {
		return ErrInvalid
	}
	var rejected error
	var expired bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r callReceipt
		result := lock(tx).Where("csid = ?", id).Limit(1).Find(&r)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if at.IsZero() {
			at = time.Now().UTC()
		}
		if at.UnixNano() < r.CreatedNS {
			return ErrInvalid
		}
		if at.UnixNano() >= r.DeadlineNS {
			if raw != "" {
				rejected = errReceiptExpired
			}
			if r.Status != "calling" {
				return nil
			}
			expired = true
			status, raw, at = "time_out", "", time.Unix(0, r.DeadlineNS).UTC()
		} else if raw == "" {
			return nil
		}
		if r.Status != "calling" {
			if r.Status == status {
				return nil
			}
			rejected = ErrConflict
			return recordAudit(tx, Audit{TenantID: r.TenantID, Action: "alert.oncall.conflict", RequestID: r.CallID})
		}
		update := tx.Model(&r).Where("status = ?", "calling").Updates(map[string]any{"status": status, "answer": raw, "finished_ns": at.UnixNano()})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return ErrConflict
		}
		if r.AlertID == "" {
			return tx.Model(&testDial{}).Where("id = ? AND result = ?", r.CallID, "calling").Updates(map[string]any{"result": status, "finished_at": at}).Error
		}
		var row alertMessage
		if err := lock(tx).Where("id = ?", r.AlertID).Take(&row).Error; err != nil {
			return err
		}
		if row.CallMode != call123 || !row.finishRound(callRequest{CallID: r.CallID, final: r.LastLevel}, status, at) {
			return ErrConflict
		}
		fields := []string{"Calls", "CallDue", "CallStatus"}
		for i := range row.Calls {
			a := &row.Calls[i]
			if a.CallID != r.CallID {
				continue
			}
			a.Answer = raw
			if status == "Yes" && row.HandledAt == nil && row.HandlerName == "" && row.HandledBy == 0 {
				row.HandlerName, row.HandledBy, a.Assigned = a.Name, r.EngineerID, true
				fields = append(fields, "HandlerName", "HandledBy")
			}
		}
		return tx.Model(&row).Select(fields).Updates(&row).Error
	})
	if err != nil {
		return err
	}
	if expired {
		zap.L().Info("call123.timeout", zap.String("csidRef", receiptRef(id)), zap.Time("deadline", at.Local()))
	}
	return rejected
}

// Continue closing outstanding siblings after confirmation, recovery,
// policy deletion or manual handling. Never re-arm a stopped alarm.
func (s Service) expireReceipts(ctx context.Context, now time.Time) error {
	var ids []string
	if err := s.DB.WithContext(ctx).Model(&callReceipt{}).Where("status = ? AND deadline_ns <= ?", "calling", now.UnixNano()).Order("deadline_ns, csid").Limit(128).Pluck("csid", &ids).Error; err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		if err := s.finishReceipt(ctx, id, "", now); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s Service) recordSubmission(ctx context.Context, call callRequest, result string, at time.Time) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// This metadata never writes the callback status, even for an early Yes.
		if err := tx.Model(&callReceipt{}).Where("csid = ?", call.CSID).Updates(map[string]any{"submit": result, "submitted_ns": at.UnixNano()}).Error; err != nil {
			return err
		}
		if call.AlertID == "" {
			return tx.Model(&testDial{}).Where("id = ?", call.CallID).Update("submit", result).Error
		}
		var row alertMessage
		if err := lock(tx).Where("id = ?", call.AlertID).Take(&row).Error; err != nil {
			return err
		}
		for i := range row.Calls {
			if row.Calls[i].CSID == call.CSID {
				row.Calls[i].Submit, row.Calls[i].SubmittedAt = result, &at
				return tx.Model(&row).Select("Calls").Updates(&row).Error
			}
		}
		return ErrConflict
	})
}

func parseReceipt(raw string) (string, string, error) {
	q, err := url.ParseQuery(raw)
	if err != nil || len(q["csid"]) != 1 || len(q["answer"]) != 1 || normalizeAnswer(q.Get("answer")) == "" || !receiptID.MatchString(q.Get("csid")) {
		return "", "", ErrInvalid
	}
	return q.Get("csid"), q.Get("answer"), nil
}
