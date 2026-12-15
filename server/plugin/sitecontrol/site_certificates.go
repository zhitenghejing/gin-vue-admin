package sitecontrol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/yeka/zip"
	"gorm.io/gorm"
)

// Only public metadata survives issuance. The tenant has at most one primary site,
// and may not have a site ID until the administrator saves the form.
type issuedSitePair struct {
	ID                 string    `gorm:"size:36;primaryKey" json:"id"`
	TenantID           string    `gorm:"size:36;not null;index" json:"tenantId"`
	AgentFingerprint   string    `gorm:"size:64;not null;uniqueIndex" json:"agentFingerprint"`
	GatewayFingerprint string    `gorm:"size:64;not null;uniqueIndex" json:"gatewayFingerprint"`
	ExpiresAt          time.Time `gorm:"not null" json:"expiresAt"`
}

func (issuedSitePair) TableName() string { return "site_control_issued_pairs" }

type SiteCertificateRequest struct {
	TenantID string `json:"tenantId"`
}

type SiteCertificateBundle struct {
	issuedSitePair
	Archive  []byte `json:"archive" swaggertype:"string" format:"byte"`
	Password string `json:"password"`
}

var errSiteCertificatePair = errors.New("请使用为该客户同次签发的两张有效证书，并核对同步和网关指纹的顺序")

func validateIssuedPair(tx *gorm.DB, tenantID, agent, gateway string) error {
	var pairs []issuedSitePair
	fingerprints := []string{agent, gateway}
	if err := tx.Where("agent_fingerprint IN ? OR gateway_fingerprint IN ?", fingerprints, fingerprints).Find(&pairs).Error; err != nil {
		return err
	}
	// Externally supplied certificates continue to work.
	for _, pair := range pairs {
		if pair.TenantID != tenantID || pair.AgentFingerprint != agent || pair.GatewayFingerprint != gateway || !time.Now().Before(pair.ExpiresAt) {
			return errSiteCertificatePair
		}
	}
	return nil
}

type siteCertificateIssuer struct {
	ca  *x509.Certificate
	key any
}

func loadSiteCertificateIssuer(caFile, keyFile string) (*siteCertificateIssuer, error) {
	if keyFile == "" {
		return nil, nil
	}
	if !filepath.IsAbs(keyFile) || !filepath.IsAbs(caFile) {
		return nil, ErrInvalid
	}
	info, err := os.Stat(keyFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, ErrUnavailable
	}
	pair, err := tls.LoadX509KeyPair(caFile, keyFile)
	if err != nil || len(pair.Certificate) != 1 {
		return nil, ErrUnavailable
	}
	ca, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !ca.BasicConstraintsValid || !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, ErrUnavailable
	}
	issuer := &siteCertificateIssuer{ca: ca, key: pair.PrivateKey}
	if !issuer.available() {
		return nil, ErrUnavailable
	}
	return issuer, nil
}

func (i *siteCertificateIssuer) available() bool {
	return i != nil && !time.Now().Before(i.ca.NotBefore) && time.Until(i.ca.NotAfter) > 0
}

func addEncryptedFile(w *zip.Writer, password, name string, contents []byte) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(0600)
	header.SetModTime(time.Now())
	header.SetPassword(password)
	header.SetEncryptionMethod(zip.AES256Encryption)
	entry, err := w.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = entry.Write(contents)
	return err
}

func (i *siteCertificateIssuer) issueClient(w *zip.Writer, bundle *SiteCertificateBundle, role string) (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	template := &x509.Certificate{
		Subject:   pkix.Name{CommonName: "gva-" + role + "-" + bundle.TenantID},
		NotBefore: time.Now().UTC().Add(-5 * time.Minute), NotAfter: bundle.ExpiresAt,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if template.NotBefore.Before(i.ca.NotBefore) {
		template.NotBefore = i.ca.NotBefore
	}
	// x509 generates a random serial when SerialNumber is nil.
	der, err := x509.CreateCertificate(rand.Reader, template, i.ca, &key.PublicKey, i.key)
	if err != nil {
		return "", err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return "", err
	}
	roots := x509.NewCertPool()
	roots.AddCert(i.ca)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: template.ExtKeyUsage}); err != nil {
		return "", err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	if err = addEncryptedFile(w, bundle.Password, role+".crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return "", err
	}
	if err = addEncryptedFile(w, bundle.Password, role+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(der)), nil
}

func (i *siteCertificateIssuer) generate(tenantID string) (SiteCertificateBundle, error) {
	var result SiteCertificateBundle
	result.ID, result.TenantID, result.Password = uuid.NewString(), tenantID, rand.Text()
	result.ExpiresAt = time.Now().UTC().Truncate(time.Second).Add(365 * 24 * time.Hour)
	if result.ExpiresAt.After(i.ca.NotAfter) {
		result.ExpiresAt = i.ca.NotAfter
	}
	var buffer bytes.Buffer
	w := zip.NewWriter(&buffer)
	var err error
	if result.AgentFingerprint, err = i.issueClient(w, &result, "agent"); err != nil {
		return SiteCertificateBundle{}, err
	}
	if result.GatewayFingerprint, err = i.issueClient(w, &result, "gateway"); err != nil {
		return SiteCertificateBundle{}, err
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.ca.Raw})
	if err = addEncryptedFile(w, result.Password, "ca.crt", ca); err != nil {
		return SiteCertificateBundle{}, err
	}
	metadata, err := json.MarshalIndent(result.issuedSitePair, "", "  ")
	if err != nil {
		return SiteCertificateBundle{}, err
	}
	if err = addEncryptedFile(w, result.Password, "fingerprints.json", metadata); err != nil {
		return SiteCertificateBundle{}, err
	}
	if err = w.Close(); err != nil {
		return SiteCertificateBundle{}, err
	}
	result.Archive = buffer.Bytes()
	return result, nil
}

func (a API) issuePair(ctx context.Context, actor uint, tenantID string) (SiteCertificateBundle, error) {
	if !a.certIssuer.available() {
		return SiteCertificateBundle{}, ErrUnavailable
	}
	if !idOK(tenantID) {
		return SiteCertificateBundle{}, ErrInvalid
	}
	var result SiteCertificateBundle
	err := a.service.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", tenantID).Error; err != nil {
			return err
		}
		var site Site
		if err := tx.Select("id").Where("tenant_id = ?", tenant.ID).Limit(1).Find(&site).Error; err != nil {
			return err
		}
		var err error
		if result, err = a.certIssuer.generate(tenant.ID); err != nil {
			return err
		}
		if err = tx.Create(&result.issuedSitePair).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: tenant.ID, SiteID: site.ID, Action: "site.certificates.issue", RequestID: result.ID})
	})
	if err != nil {
		return SiteCertificateBundle{}, err
	}
	return result, nil
}

// @Tags SiteControl
// @Summary 签发夜莺同步及远程网关客户端证书
// @Security ApiKeyAuth
// @Param data body SiteCertificateRequest true "客户"
// @Success 200 {object} response.Response{data=SiteCertificateBundle}
// @Router /site-control/site/certificates [post]
func (a API) issueSiteCertificates(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input SiteCertificateRequest
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.issuePair(c.Request.Context(), actor.ID, input.TenantID)
	writeResult(c, result, err)
}
