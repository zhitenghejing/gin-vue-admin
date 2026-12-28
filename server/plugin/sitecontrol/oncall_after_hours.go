package sitecontrol

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	call123     = "call123"
	callPreview = "call123-preview"
)

var beijing = time.FixedZone("CST", 8*3600)

type afterHoursPolicy struct {
	IgnoreNational bool              `json:"ignoreNational"`
	Days           []int             `json:"days"`
	Start          string            `json:"start"`
	End            string            `json:"end"`
	Exceptions     map[string]string `json:"exceptions"`
	DelayMinutes   int               `json:"delayMinutes"`
	DelaySeconds   int               `json:"delaySeconds"`
	DelayPeriods   []delayPeriod     `json:"delayPeriods"`
	Contacts       []onCallContact   `json:"contacts"`
}

// Each boundary includes its full minute in Beijing time. A later start
// than end describes one continuous period across midnight.
type delayPeriod struct {
	Start        string `json:"start"`
	End          string `json:"end"`
	DelayMinutes int    `json:"delayMinutes"`
	DelaySeconds int    `json:"delaySeconds"`
}

func (p delayPeriod) contains(clock string) bool {
	if p.Start > p.End {
		return clock >= p.Start || clock <= p.End
	}
	return clock >= p.Start && clock <= p.End
}

func (a afterHoursPolicy) delayAt(now time.Time) (int, int) {
	clock := now.In(beijing).Format("15:04")
	for _, p := range a.DelayPeriods {
		if p.contains(clock) {
			return p.DelayMinutes, p.DelaySeconds
		}
	}
	return a.DelayMinutes, a.DelaySeconds
}

func validDelay(minutes, seconds int) bool {
	return minutes >= 0 && minutes <= 120 && seconds >= 0 && seconds <= 59 &&
		minutes*60+seconds >= 1 && minutes*60+seconds <= 7200
}

func (a *afterHoursPolicy) validateDelays() error {
	// Older clients omit the delay when creating a default policy.
	if a.DelayMinutes == 0 && a.DelaySeconds == 0 && a.DelayPeriods == nil {
		a.DelayMinutes = 5
	}
	if len(a.DelayPeriods) > 3 {
		return fmt.Errorf("%w，含默认时段最多设置 4 个时段", ErrInvalid)
	}
	if !validDelay(a.DelayMinutes, a.DelaySeconds) {
		return fmt.Errorf("%w，默认恢复等待时间应为 1 秒至 120 分钟", ErrInvalid)
	}
	for i, p := range a.DelayPeriods {
		for _, clock := range []string{p.Start, p.End} {
			if _, err := time.Parse("15:04", clock); err != nil || len(clock) != 5 {
				return fmt.Errorf("%w，请检查时段 %d 的起止时间", ErrInvalid, i+1)
			}
		}
		if !validDelay(p.DelayMinutes, p.DelaySeconds) {
			return fmt.Errorf("%w，时段 %d 的恢复等待时间应为 1 秒至 120 分钟", ErrInvalid, i+1)
		}
		for j, prev := range a.DelayPeriods[:i] {
			if prev.contains(p.Start) || p.contains(prev.Start) {
				return fmt.Errorf("%w，时段 %d 与时段 %d 重叠", ErrInvalid, j+1, i+1)
			}
		}
	}
	return nil
}

const maxCallLevels = 4

// Legacy strategies stored one person at each position without a level.
// Keep the original position for those entries and the selection order
// within each level. Empty rows in old drafts are not destinations.
func (a *afterHoursPolicy) normalizeContacts() error {
	contacts := make([]onCallContact, 0, len(a.Contacts))
	for i, c := range a.Contacts {
		if c.Level == 0 {
			c.Level = i + 1
		}
		if c.Level < 1 || c.Level > maxCallLevels {
			return fmt.Errorf("%w，责任工程师级别应为 1 至 4", ErrInvalid)
		}
		if c.EngineerID == 0 && c.EmployeeID == "" && strings.TrimSpace(c.Name) == "" && strings.TrimSpace(c.Phone) == "" {
			continue
		}
		contacts = append(contacts, c)
	}
	slices.SortStableFunc(contacts, func(x, y onCallContact) int { return x.Level - y.Level })
	a.Contacts = contacts
	return nil
}

func (a *afterHoursPolicy) validate() error { return a.validateContacts(true) }
func (a *afterHoursPolicy) validateContacts(required bool) error {
	if err := a.validateDelays(); err != nil {
		return err
	}
	_, e1 := time.Parse("15:04", a.Start)
	_, e2 := time.Parse("15:04", a.End)
	if e1 != nil || e2 != nil || len(a.Start) != 5 || len(a.End) != 5 || a.Start >= a.End {
		return fmt.Errorf("%w，请填写当天的上班和下班时间", ErrInvalid)
	}
	var seen [8]bool
	for _, d := range a.Days {
		if d < 1 || d > 7 || seen[d] {
			return ErrInvalid
		}
		seen[d] = true
	}
	if err := validateExceptions(a.Exceptions); err != nil {
		return err
	}
	if err := a.normalizeContacts(); err != nil {
		return err
	}
	if required && len(a.Contacts) == 0 {
		return fmt.Errorf("%w，请至少选择一位责任工程师", ErrInvalid)
	}
	numbers := map[string]bool{}
	for i := range a.Contacts {
		c := &a.Contacts[i]
		if !validDialMode(c.DialMode) {
			return fmt.Errorf("%w，请检查拨号方式", ErrInvalid)
		}
		if !required && c.Phone == "" && (c.Name == "" || textField(&c.Name, 40)) {
			continue
		}
		if !textField(&c.Name, 40) || !onCallPhone.MatchString(c.Phone) {
			return fmt.Errorf("%w，请填写责任人姓名和有效号码", ErrInvalid)
		}
		n := strings.TrimPrefix(c.Phone, "+")
		if digits := mobileDigits(c.Phone); digits != "" {
			n = digits
		} else if len(n) == 13 {
			n = strings.TrimPrefix(n, "86")
		}
		key := fmt.Sprintf("%d/%s", c.Level, n)
		if numbers[key] {
			return fmt.Errorf("%w，同一级的电话号码不能重复", ErrInvalid)
		}
		numbers[key] = true
	}
	return nil
}

func validateExceptions(dates map[string]string) error {
	if len(dates) > 730 {
		return fmt.Errorf("%w，调班调休日期最多 730 天", ErrInvalid)
	}
	for date, kind := range dates {
		if _, err := time.Parse(time.DateOnly, date); err != nil || (kind != "holiday" && kind != "work") {
			return fmt.Errorf("%w，请检查节假日和调休日期", ErrInvalid)
		}
	}
	return nil
}

func (a afterHoursPolicy) period(now time.Time) (string, bool) {
	local := now.In(beijing)
	day := (int(local.Weekday())+6)%7 + 1
	working := false
	for _, d := range a.Days {
		if d == day {
			working = true
		}
	}
	label := "工作日"
	date := local.Format(time.DateOnly)
	calendar := onCallCalendars[local.Year()]
	switch a.Exceptions[date] {
	case "holiday":
		return "客户调休", true
	case "work":
		working = true
		label = "客户调班"
	default:
		if !a.IgnoreNational {
			if holiday := calendar.Holidays[date]; holiday != "" {
				return holiday + " · 放假", true
			}
			if calendar.Workdays[date] {
				working = true
				label = "法定补班"
			}
		}
	}
	if !working {
		if day >= 6 {
			return "周末", true
		}
		return "休息日", true
	}
	clock := local.Format("15:04")
	if clock < a.Start {
		return label + " · 上班前", true
	}
	if clock >= a.End {
		return label + " · 下班后", true
	}
	return label + " · 工作时间", false
}

func (row *alertMessage) planAfterHours(p onCallPolicy, now time.Time) {
	period, eligible := p.AfterHours.period(now)
	row.CallPeriod, row.CallReceivedAt = period, &now
	row.CallDelayMinutes, row.CallDelaySeconds = p.AfterHours.delayAt(now)
	row.CallMode, row.CallVersion = p.Mode, p.Version
	switch {
	case row.Severity != 1:
		row.CallStatus = "not_critical"
	case !eligible:
		row.CallStatus = "work_hours"
	default:
		due := now.Add(time.Duration(row.CallDelayMinutes*60+row.CallDelaySeconds) * time.Second)
		row.CallStatus, row.CallDue = "delayed", &due
	}
}

// One reservation covers the supplier's entire five-try sequence for one person.
func (row *alertMessage) reservePhone(contact onCallContact, now time.Time, timeout time.Duration) callRequest {
	id := uuid.NewString()
	level := contact.Level
	if level == 0 {
		level = len(row.Calls) + 1
	}
	row.Calls = append(row.Calls, onCallAttempt{Level: level, CallID: id, Name: contact.Name, MaskedPhone: "****" + contact.Phone[len(contact.Phone)-4:], StartedAt: now, UpdatedAt: now, Result: "calling"})
	deadline := now.Add(timeout)
	row.CallStatus, row.CallDue = "waiting", &deadline
	return callRequest{AlertID: row.ID, CallID: id, Phone: contact.Phone, ConfirmKey: "1", Level: level}
}

// Contacts are sorted by level, with the original order preserved inside it.
func levelEnd(contacts []onCallContact, start int) int {
	end := start + 1
	for end < len(contacts) && contacts[end].Level == contacts[start].Level {
		end++
	}
	return end
}

func (row *alertMessage) finishRound(call callRequest, result string, now time.Time) bool {
	pos := slices.IndexFunc(row.Calls, func(a onCallAttempt) bool { return a.CallID == call.CallID })
	if pos < 0 || row.Calls[pos].Result != "calling" {
		return false
	}
	attempt := &row.Calls[pos]
	attempt.UpdatedAt = now
	switch result {
	case "Yes":
		attempt.Result = "confirmed"
	case "answer_fail", "time_out":
		attempt.Result = result
	case "No":
		attempt.Result = "unconfirmed"
	default:
		attempt.Result = "unknown"
	}
	if row.CallStatus == "answer_fail" && result == "Yes" {
		row.CallStatus = "confirmed"
	}
	if row.CallStatus != "waiting" {
		return true
	}
	if attempt.Result == "answer_fail" {
		row.CallStatus, row.CallDue = "answer_fail", nil
		return true
	}
	if attempt.Result == "confirmed" {
		row.CallStatus, row.CallDue = "confirmed", nil
		return true
	}
	unknown := false
	for _, peer := range row.Calls {
		if peer.Level != attempt.Level {
			continue
		}
		if peer.Result == "calling" {
			return true
		}
		if peer.Result == "unknown" {
			unknown = true
		}
	}
	switch {
	case unknown:
		row.CallStatus, row.CallDue = "unknown", nil
	case call.final:
		row.CallStatus, row.CallDue = "exhausted", nil
	default:
		row.CallStatus, row.CallDue = "pending", &now
	}
	return true
}

// Rehearsal uses a virtual Beijing clock and the same decision functions as the
// worker. It never persists a policy, creates an incident or contacts a gateway.
type onCallRehearsal struct {
	Policy    afterHoursPolicy `json:"policy"`
	At        string           `json:"at"`
	Severity  int              `json:"severity"`
	Scenario  string           `json:"scenario"`
	ConfirmAt int              `json:"confirmAt,omitempty"`
}

func (r onCallRehearsal) run() (alertMessage, error) {
	var row alertMessage
	now, err := time.ParseInLocation("2006-01-02 15:04", r.At, beijing)
	if err != nil || now.Year() < 2000 || now.Year() > 2099 || (r.Severity != 1 && r.Severity != 2) || len(r.Policy.Contacts) == 0 {
		return row, ErrInvalid
	}
	for i := range r.Policy.Contacts {
		c := &r.Policy.Contacts[i]
		if c.Name == "" {
			c.Name = fmt.Sprintf("示例工程师%d", i+1)
		}
		// Rehearsal never needs an actual destination.
		c.Phone = fmt.Sprintf("000000%d", i+1)
	}
	if err := r.Policy.validate(); err != nil {
		return row, err
	}
	confirmed := map[string]int{"first": 1, "second": 2, "third": 3, "fourth": 4}
	switch r.Scenario {
	case "person":
		if r.ConfirmAt < 1 || r.ConfirmAt > len(r.Policy.Contacts) {
			return row, ErrInvalid
		}
	case "first", "second", "third", "fourth", "exhausted", "early", "mid", "unknown", "time_out", "answer_fail":
	default:
		return row, ErrInvalid
	}
	row.Severity = r.Severity
	row.planAfterHours(onCallPolicy{Mode: callPreview, AfterHours: &r.Policy}, now)
	if row.CallDue == nil {
		return row, nil
	}
	recovered := func(at time.Time) {
		ts := at.Unix()
		row.RecoveredAt = &ts
		row.CallDue = nil
		row.CallStatus = "stopped"
	}
	if r.Scenario == "early" {
		recovered(row.CallDue.Add(-min(30*time.Second, row.CallDue.Sub(now)/2)))
		return row, nil
	}
	contacts := r.Policy.Contacts
	for i := 0; i < len(contacts) && row.CallDue != nil; {
		start := *row.CallDue
		end := levelEnd(contacts, i)
		calls := make([]callRequest, 0, end-i)
		for _, contact := range contacts[i:end] {
			call := row.reservePhone(contact, start, call123Timeout)
			call.final = end == len(contacts)
			calls = append(calls, call)
		}
		if r.Scenario == "mid" && (i > 0 || end == len(contacts)) {
			recovered(start.Add(4 * time.Second))
		}
		for j, call := range calls {
			result, at := "No", start.Add(150*time.Second)
			if (j == 0 && call.Level == confirmed[r.Scenario]) || (r.Scenario == "person" && i+j+1 == r.ConfirmAt) {
				result, at = "Yes", start.Add(12*time.Second)
			} else if r.Scenario == "time_out" {
				result, at = "time_out", start.Add(call123Timeout)
			} else if r.Scenario == "answer_fail" && j == 0 {
				result, at = "answer_fail", start.Add(time.Second)
			} else if r.Scenario == "unknown" && j == 0 {
				result = "unknown"
			}
			row.finishRound(call, result, at)
		}
		i = end
	}
	return row, nil
}
