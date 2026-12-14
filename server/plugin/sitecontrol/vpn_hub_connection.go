package sitecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type vpnServerOption struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Protocol   string `json:"protocol"`
}

type vpnServerConnection struct {
	Profiles    []vpnServerOption `json:"profiles"`
	SelectedID  string            `json:"selectedId"`
	Unavailable bool              `json:"unavailable"`
}

type vpnServerCatalog struct {
	profiles     []vpnServerOption
	hubs         map[string]*vpnHub
	enrollmentID string
	enrollment   *vpnConfig
}

type vpnServerSelection struct {
	ID        uint   `gorm:"primaryKey;autoIncrement:false"`
	ProfileID string `gorm:"size:40;not null"`
}

func (vpnServerSelection) TableName() string { return "site_control_vpn_server_selections" }

var vpnServerProfileID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

func loadVPNServerCatalog(path string) (*vpnServerCatalog, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("VPN server catalog requires an absolute path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var profiles []struct {
		vpnServerOption
		ControlDir     string `json:"controlDir"`
		EnrollmentFile string `json:"enrollmentFile"`
	}
	if err := json.Unmarshal(raw, &profiles); err != nil {
		return nil, err
	}
	if len(profiles) == 0 {
		return nil, errors.New("VPN server catalog must contain at least one profile")
	}
	catalog := &vpnServerCatalog{profiles: make([]vpnServerOption, 0, len(profiles)), hubs: make(map[string]*vpnHub, len(profiles))}
	for index, profile := range profiles {
		if !vpnServerProfileID.MatchString(profile.ID) || catalog.hubs[profile.ID] != nil || !textField(&profile.Label, 100) ||
			!vpnHostValid(profile.RemoteHost) || profile.RemotePort < 1 || profile.RemotePort > 65535 ||
			(profile.Protocol != "udp" && profile.Protocol != "tcp") || !filepath.IsAbs(profile.ControlDir) {
			return nil, fmt.Errorf("invalid VPN server catalog entry %d", index+1)
		}
		catalog.profiles = append(catalog.profiles, profile.vpnServerOption)
		catalog.hubs[profile.ID] = &vpnHub{dir: profile.ControlDir}
		if profile.EnrollmentFile != "" {
			if catalog.enrollment != nil || !filepath.IsAbs(profile.EnrollmentFile) {
				return nil, errors.New("only one shared VPN profile may have an absolute enrollment file")
			}
			cfg, err := loadVPNConfig(profile.EnrollmentFile)
			if err != nil {
				return nil, err
			}
			if cfg.managed == nil || !cfg.managed.pool.IsValid() || cfg.managed.pool == cfg.managed.subnet || len(cfg.Sites) != 0 ||
				cfg.RemoteHost != profile.RemoteHost || cfg.RemotePort != profile.RemotePort || cfg.Protocol != profile.Protocol {
				return nil, errors.New("shared VPN enrollment requires a dedicated pool and matching server endpoint")
			}
			catalog.enrollmentID, catalog.enrollment = profile.ID, cfg
		}
	}
	return catalog, nil
}

func (c *vpnServerCatalog) overview(ctx context.Context, db *gorm.DB) (vpnHubOverview, error) {
	var selection vpnServerSelection
	if err := db.WithContext(ctx).First(&selection, 1).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return vpnHubOverview{}, err
	}
	connection := vpnServerConnection{Profiles: c.profiles, SelectedID: selection.ProfileID}
	var overview vpnHubOverview
	if selection.ProfileID != "" {
		hub := c.hubs[selection.ProfileID]
		if hub == nil {
			connection.Unavailable = true
		} else {
			status, err := hub.overview(ctx)
			connection.Unavailable = err != nil
			if err == nil {
				overview = status
			}
		}
	}
	overview.Connection = &connection
	return overview, nil
}

func (c *vpnServerCatalog) selectProfile(ctx context.Context, db *gorm.DB, actor uint, profileID, previousID string) error {
	if c == nil {
		return ErrDenied
	}
	hub := c.hubs[profileID]
	if hub == nil || (previousID != "" && !vpnServerProfileID.MatchString(previousID)) {
		return ErrInvalid
	}
	if _, err := hub.overview(ctx); err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var selected vpnServerSelection
		err := lock(tx).First(&selected, 1).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if selected.ProfileID == profileID {
			return nil
		}
		if selected.ProfileID != previousID {
			return ErrConflict
		}
		var result *gorm.DB
		if selected.ID == 0 {
			result = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&vpnServerSelection{ID: 1, ProfileID: profileID})
		} else {
			result = tx.Model(&selected).Where("profile_id = ?", previousID).Update("profile_id", profileID)
		}
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrConflict
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "vpn.hub.server.select", RequestID: vpnDigest([]byte(profileID))[:32]})
	})
}
