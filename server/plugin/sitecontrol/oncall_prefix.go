package sitecontrol

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

//go:embed phone/phone.dat.gz
var bundledPhoneData []byte

const phoneSource = "https://raw.githubusercontent.com/kurisu994/phone_data/main/phone.dat"
const maxPhoneBytes = 8 << 20

type phoneSnapshot struct {
	Version   string    `json:"version" gorm:"primaryKey;size:4"`
	UpdatedAt time.Time `json:"updatedAt"`
	Data      []byte    `json:"-"`
}

func (phoneSnapshot) TableName() string { return "site_control_phone_snapshots" }

type phoneCorrection struct {
	Prefix string `json:"prefix" gorm:"primaryKey;size:7"`
	Area   string `json:"area" gorm:"size:24"`
}

func (phoneCorrection) TableName() string { return "site_control_phone_corrections" }

type phoneIndex struct {
	version string
	rows    []byte
	cities  map[uint32]string
}

var mobilePattern = regexp.MustCompile(`^(?:\+?86|0)?(1[3-9][0-9]{9})$`)
var prefixPattern = regexp.MustCompile(`^1[3-9][0-9]{5}$`)
var areaPattern = regexp.MustCompile(`^[\p{Han}]{2,24}$`)

func mobileDigits(phone string) string {
	if match := mobilePattern.FindStringSubmatch(phone); match != nil {
		return match[1]
	}
	return ""
}

// Validate offsets and sort order once, before accepting an untrusted snapshot.
// The 9-byte index rows can then be searched in place without a map of 500k keys.
func parsePhoneIndex(data []byte) (*phoneIndex, error) {
	if len(data) < 8 || len(data) > maxPhoneBytes {
		return nil, ErrInvalid
	}
	version := string(data[:4])
	if _, err := time.Parse("0601", version); err != nil {
		return nil, ErrInvalid
	}
	offset := int(binary.LittleEndian.Uint32(data[4:8]))
	if offset < 8 || offset > len(data) || (len(data)-offset)%9 != 0 {
		return nil, ErrInvalid
	}
	idx := &phoneIndex{version: version, rows: data[offset:], cities: map[uint32]string{}}
	var last uint32
	total, local := 0, 0
	for row := idx.rows; len(row) > 0; row = row[9:] {
		prefix, pos := binary.LittleEndian.Uint32(row), binary.LittleEndian.Uint32(row[4:])
		if prefix <= last || pos < 8 || pos >= uint32(offset) {
			return nil, ErrInvalid
		}
		last = prefix
		if prefix < 1300000 || prefix > 1999999 {
			continue
		}
		if _, ok := idx.cities[pos]; !ok {
			record := data[pos:min(int(pos)+256, offset)]
			end := bytes.IndexByte(record, 0)
			if end < 0 || !utf8.Valid(record[:end]) {
				return nil, ErrInvalid
			}
			parts := strings.Split(string(record[:end]), "|")
			if len(parts) < 2 || !areaPattern.MatchString(parts[0]) || !areaPattern.MatchString(parts[1]) {
				return nil, ErrInvalid
			}
			area := parts[0]
			if parts[0] != parts[1] {
				area += parts[1]
			}
			idx.cities[pos] = area
		}
		total++
		if idx.cities[pos] == "上海" {
			local++
		}
	}
	if total < 500000 || local < 15000 || local > 40000 {
		return nil, ErrInvalid
	}
	return idx, nil
}

func (idx *phoneIndex) lookup(prefix string) string {
	n, _ := strconv.Atoi(prefix)
	count := len(idx.rows) / 9
	at := func(i int) int { return int(binary.LittleEndian.Uint32(idx.rows[i*9:])) }
	i := sort.Search(count, func(i int) bool { return at(i) >= n })
	if i == count || at(i) != n {
		return ""
	}
	return idx.cities[binary.LittleEndian.Uint32(idx.rows[i*9+4:])]
}

var bundledIndex = sync.OnceValues(func() (*phoneIndex, error) {
	r, err := gzip.NewReader(bytes.NewReader(bundledPhoneData))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, maxPhoneBytes+1))
	if err != nil {
		return nil, err
	}
	return parsePhoneIndex(raw)
})

// Snapshot versions are immutable. Check the DB before using the in-process cache
// so multiple workers see the same active version without restart.
var cachedPhoneIndex atomic.Pointer[phoneIndex]

func activePhoneIndex(tx *gorm.DB) (*phoneIndex, time.Time, error) {
	base, err := bundledIndex()
	if err != nil {
		return nil, time.Time{}, err
	}
	var snap phoneSnapshot
	q := tx.Omit("Data").Where("version > ?", base.version).Order("version DESC").Limit(1).Find(&snap)
	if q.Error != nil || q.RowsAffected == 0 {
		return base, time.Time{}, q.Error
	}
	idx := cachedPhoneIndex.Load()
	if idx == nil || idx.version != snap.Version {
		if err := tx.First(&snap, "version = ?", snap.Version).Error; err != nil {
			return nil, time.Time{}, err
		}
		idx, err = parsePhoneIndex(snap.Data)
		if err != nil || idx.version != snap.Version {
			return nil, time.Time{}, ErrUnavailable
		}
		cachedPhoneIndex.Store(idx)
	}
	return idx, snap.UpdatedAt, nil
}

type dialLookup struct {
	Phone    string `json:"phone"`
	DialMode string `json:"dialMode"`
}
type dialPlan struct {
	Version     string     `json:"version"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	Prefix      string     `json:"prefix,omitempty"`
	Area        string     `json:"area,omitempty"`
	Corrected   bool       `json:"corrected"`
	Destination string     `json:"destination,omitempty"`
	Mode        string     `json:"mode"`
	Prefixed    bool       `json:"prefixed"`
}

func validDialMode(mode string) bool {
	return mode == "" || mode == "auto" || mode == "zero" || mode == "direct"
}

// An empty number returns library metadata. A seven-digit query looks up a prefix.
// Only a mainland mobile destination is rewritten for the Shanghai trunk.
func resolveDial(tx *gorm.DB, phone, mode string) (dialPlan, error) {
	out := dialPlan{Destination: phone, Mode: mode}
	if !validDialMode(mode) || (phone != "" && !onCallPhone.MatchString(phone)) {
		return out, ErrInvalid
	}
	if out.Mode == "" {
		out.Mode = "auto"
	}
	mobile := mobileDigits(phone)
	if mobile != "" {
		out.Prefix = mobile[:7]
	} else if prefixPattern.MatchString(phone) {
		out.Prefix = phone
	}
	idx, at, err := activePhoneIndex(tx)
	if err != nil {
		return out, err
	}
	out.Version = "20" + idx.version
	if !at.IsZero() {
		out.UpdatedAt = &at
	}
	if out.Prefix != "" {
		var correction phoneCorrection
		q := tx.Where("prefix = ?", out.Prefix).Limit(1).Find(&correction)
		if q.Error != nil {
			return out, q.Error
		}
		out.Corrected = q.RowsAffected != 0
		out.Area = correction.Area
		if !out.Corrected {
			out.Area = idx.lookup(out.Prefix)
		}
	}
	if mobile == "" {
		return out, nil
	}
	if out.Mode == "auto" && out.Area == "" {
		out.Prefixed = strings.HasPrefix(phone, "0")
		return out, nil
	}
	out.Destination = mobile
	out.Prefixed = out.Mode == "zero" || (out.Mode == "auto" && out.Area != "上海")
	if out.Prefixed {
		out.Destination = "0" + mobile
	}
	return out, nil
}

func (s Service) correctPhone(ctx context.Context, actor uint, in phoneCorrection) error {
	if !prefixPattern.MatchString(in.Prefix) || (in.Area != "" && (!areaPattern.MatchString(in.Area) || (strings.Contains(in.Area, "上海") && in.Area != "上海"))) {
		return fmt.Errorf("%w，请检查手机号段和归属地", ErrInvalid)
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.Area == "" {
			if err := tx.Delete(&phoneCorrection{}, "prefix = ?", in.Prefix).Error; err != nil {
				return err
			}
		} else if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "prefix"}}, DoUpdates: clause.AssignmentColumns([]string{"area"})}).Create(&in).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "alert.oncall.prefix", RequestID: in.Prefix})
	})
}

func (s Service) installPhoneData(ctx context.Context, actor uint, data []byte) (bool, error) {
	idx, err := parsePhoneIndex(data)
	if err != nil || idx.version > time.Now().In(beijing).Format("0601") {
		return false, fmt.Errorf("%w，号段库校验失败，保留原版本", ErrInvalid)
	}
	changed := false
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, _, err := activePhoneIndex(tx)
		if err != nil || current.version >= idx.version {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&phoneSnapshot{Version: idx.version, Data: data})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		changed = true
		if err := tx.Where("version < ?", idx.version).Delete(&phoneSnapshot{}).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "alert.oncall.update", RequestID: idx.version})
	})
	return changed, err
}

func (s Service) updatePhoneData(ctx context.Context, actor uint) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, phoneSource, nil)
	if err != nil {
		return false, err
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	failure := fmt.Errorf("%w，无法下载号段库，保留原版本", ErrUnavailable)
	if err != nil {
		return false, failure
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, failure
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPhoneBytes+1))
	if err != nil {
		return false, failure
	}
	return s.installPhoneData(ctx, actor, data)
}
