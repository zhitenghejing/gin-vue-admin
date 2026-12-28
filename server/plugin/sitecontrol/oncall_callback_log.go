package sitecontrol

import (
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Include misrouted requests without exposing legacy keys or raw query strings.
func IsCall123CallbackPath(path string) bool {
	p := strings.ToLower(path)
	return strings.HasPrefix(strings.TrimPrefix(p, "/api"), "/oncall123/") ||
		strings.Contains(p, "/companyphone!notice.act") ||
		strings.Contains(p, "/site-control/alerts/oncall/call123/callback")
}

func callbackLogPath(path string) string {
	if len(path) > 256 {
		return "[oversize]"
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		switch strings.ToLower(part) {
		case "", "api", "oncall123", "callback", "companyphone!notice.act", "site-control", "alerts", "oncall", "call123":
		default:
			parts[i] = "[redacted]"
		}
	}
	return strings.Join(parts, "/")
}

// A live CSID alone can authorize a receipt. Correlate using a digest.
func receiptRef(id string) string {
	if !receiptID.MatchString(id) {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

type callbackWriter struct {
	http.ResponseWriter
	status int
}

func (w *callbackWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func callbackReason(r *http.Request, status int, q url.Values, parseErr error) string {
	switch {
	case status >= 500:
		return "server_error"
	case status >= 300 && status < 400:
		return "redirect"
	case r.Method != http.MethodGet:
		return "wrong_method"
	case status == 404 && r.URL.Path != callbackPath && r.URL.Path != "/api"+callbackPath:
		return "wrong_path"
	case status == 404:
		return "unknown_csid"
	case status == 409:
		return "conflict"
	case status == 410:
		return "expired"
	case status == 200:
		return "accepted"
	case parseErr != nil:
		return "malformed_query"
	case len(q["csid"]) != 1 || !receiptID.MatchString(q.Get("csid")):
		return "invalid_csid"
	case len(q["answer"]) != 1 || normalizeAnswer(q.Get("answer")) == "":
		return "invalid_answer"
	default:
		return "rejected"
	}
}

// Wrap outside the router to observe even redirects and unmatched methods/paths.
// Never read a rejected request body or log arbitrary parameter values.
func WithCall123CallbackLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsCall123CallbackPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		out := &callbackWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(out, r)
		q, err := url.ParseQuery(r.URL.RawQuery)
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		reported := net.ParseIP(r.Header.Get("CF-Connecting-IP"))
		if reported == nil {
			first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
			reported = net.ParseIP(strings.TrimSpace(first))
		}
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		fields := []zap.Field{
			zap.Time("receivedAt", start), zap.String("peerIP", peer),
			zap.String("method", r.Method), zap.String("path", callbackLogPath(r.URL.Path)),
			zap.String("contentType", kind), zap.Int64("contentLength", r.ContentLength),
			zap.Int("csidCount", len(q["csid"])), zap.Int("answerCount", len(q["answer"])),
			zap.Int("status", out.status), zap.String("reason", callbackReason(r, out.status, q, err)),
		}
		if reported != nil {
			fields = append(fields, zap.String("reportedIP", reported.String()))
		}
		if len(q["csid"]) == 1 {
			fields = append(fields, zap.String("csidRef", receiptRef(q.Get("csid"))))
		}
		if len(q["answer"]) == 1 && normalizeAnswer(q.Get("answer")) != "" {
			fields = append(fields, zap.String("answer", q.Get("answer")))
		}
		zap.L().Info("call123.callback", fields...)
	})
}
