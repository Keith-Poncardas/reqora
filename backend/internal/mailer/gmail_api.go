package mailer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	stdmail "net/mail"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"

	"reqora/backend/internal/config"
)

const (
	gmailTokenRefreshBuffer = 60 * time.Second
	maxGmailResponseBytes   = 8192
)

// GmailAPITransport delivers multipart RFC 2822 transactional emails over
// HTTPS (port 443) via Google's Gmail REST API using OAuth 2.0 refresh-token
// authentication and Go's standard library net/http (zero third-party SDKs).
// It enables reliable free-tier delivery (~500 emails/day with native gmail.com
// SPF/DKIM/DMARC alignment) on Render Free Web Services where outbound TCP
// ports 25, 465, and 587 are blocked.
type GmailAPITransport struct {
	cfg        config.SMTPConfig
	httpClient *http.Client
	tokenURL   string
	sendURL    string
	now        func() time.Time

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewGmailAPITransport constructs a validated HTTPS Gmail REST API transport.
func NewGmailAPITransport(cfg config.SMTPConfig) (*GmailAPITransport, error) {
	if strings.TrimSpace(cfg.GmailClientID) == "" || strings.TrimSpace(cfg.GmailClientSecret) == "" {
		return nil, errors.New("gmail_api transport requires GMAIL_CLIENT_ID and GMAIL_CLIENT_SECRET (or GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET)")
	}
	if strings.TrimSpace(cfg.GmailRefreshToken) == "" {
		return nil, errors.New("gmail_api transport requires GMAIL_REFRESH_TOKEN")
	}
	if strings.TrimSpace(cfg.FromAddress) == "" {
		return nil, errors.New("gmail_api transport requires non-empty SMTP_FROM")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	tokenURL := strings.TrimSpace(cfg.GmailTokenURL)
	if tokenURL == "" {
		tokenURL = config.DefaultGmailTokenURL
	}
	sendURL := strings.TrimSpace(cfg.GmailSendURL)
	if sendURL == "" {
		sendURL = config.DefaultGmailSendURL
	}

	return &GmailAPITransport{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		tokenURL: tokenURL,
		sendURL:  sendURL,
		now:      func() time.Time { return time.Now().UTC() },
	}, nil
}

// Name returns the canonical non-secret transport identifier for logs and metrics.
func (*GmailAPITransport) Name() string {
	return string(config.EmailTransportGmailAPI)
}

// BuildRawMIME constructs a sanitized RFC 2822 plain-text or multipart/alternative
// MIME message ready for Gmail API base64url encoding.
func (t *GmailAPITransport) BuildRawMIME(msg Message) ([]byte, error) {
	to := strings.TrimSpace(msg.To)
	if to == "" || strings.ContainsAny(to, "\r\n") {
		return nil, NewPermanentError(errors.New("invalid recipient email address"))
	}
	parsedTo, err := stdmail.ParseAddress(to)
	if err != nil || strings.TrimSpace(parsedTo.Address) == "" {
		return nil, NewPermanentError(errors.New("invalid recipient email address"))
	}

	subject := SanitizeHeaderValue(msg.Subject)
	if subject == "" {
		return nil, NewPermanentError(errors.New("email subject cannot be empty"))
	}

	fromName := SanitizeHeaderValue(t.cfg.FromName)
	fromAddr := (&stdmail.Address{
		Name:    fromName,
		Address: strings.TrimSpace(t.cfg.FromAddress),
	}).String()

	textBody := strings.TrimSpace(msg.TextBody)
	if textBody == "" {
		textBody = subject
	}
	htmlBody := strings.TrimSpace(msg.HTMLBody)

	var buf bytes.Buffer
	writeHeader := func(key, value string) {
		buf.WriteString(key)
		buf.WriteString(": ")
		buf.WriteString(value)
		buf.WriteString("\r\n")
	}

	writeHeader("From", fromAddr)
	writeHeader("To", parsedTo.Address)
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", subject))
	writeHeader("Date", t.now().UTC().Format(time.RFC1123Z))
	writeHeader("MIME-Version", "1.0")

	if htmlBody == "" {
		writeHeader("Content-Type", `text/plain; charset="UTF-8"`)
		writeHeader("Content-Transfer-Encoding", "quoted-printable")
		buf.WriteString("\r\n")
		if err := writeQuotedPrintable(&buf, textBody); err != nil {
			return nil, fmt.Errorf("encode plain text body: %w", err)
		}
		return buf.Bytes(), nil
	}

	var multipartBody bytes.Buffer
	mw := multipart.NewWriter(&multipartBody)
	boundary := mw.Boundary()

	writeHeader("Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, boundary))
	buf.WriteString("\r\n")

	textHeaders := textproto.MIMEHeader{}
	textHeaders.Set("Content-Type", `text/plain; charset="UTF-8"`)
	textHeaders.Set("Content-Transfer-Encoding", "quoted-printable")
	textPart, err := mw.CreatePart(textHeaders)
	if err != nil {
		return nil, fmt.Errorf("create plain text mime part: %w", err)
	}
	if err := writeQuotedPrintable(textPart, textBody); err != nil {
		return nil, fmt.Errorf("write plain text mime part: %w", err)
	}

	htmlHeaders := textproto.MIMEHeader{}
	htmlHeaders.Set("Content-Type", `text/html; charset="UTF-8"`)
	htmlHeaders.Set("Content-Transfer-Encoding", "quoted-printable")
	htmlPart, err := mw.CreatePart(htmlHeaders)
	if err != nil {
		return nil, fmt.Errorf("create html mime part: %w", err)
	}
	if err := writeQuotedPrintable(htmlPart, htmlBody); err != nil {
		return nil, fmt.Errorf("write html mime part: %w", err)
	}

	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}
	buf.Write(multipartBody.Bytes())
	return buf.Bytes(), nil
}

// Send exchanges/reuses the OAuth2 access token and delivers msg over HTTPS via
// Gmail's users.messages.send endpoint. If a cached access token is rejected
// with 401 Unauthorized, Send refreshes the token and retries once.
func (t *GmailAPITransport) Send(ctx context.Context, msg Message) error {
	rawMIME, err := t.BuildRawMIME(msg)
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(rawMIME)

	token, fromCache, err := t.getAccessToken(ctx, false)
	if err != nil {
		return err
	}

	status, sendErr := t.postSend(ctx, token, encoded)
	if sendErr == nil {
		return nil
	}
	if status == http.StatusUnauthorized && fromCache {
		t.invalidateToken(token)
		freshToken, _, refreshErr := t.getAccessToken(ctx, true)
		if refreshErr != nil {
			return refreshErr
		}
		_, retryErr := t.postSend(ctx, freshToken, encoded)
		return retryErr
	}
	return sendErr
}

func (t *GmailAPITransport) invalidateToken(stale string) {
	t.mu.Lock()
	if t.accessToken == stale {
		t.accessToken = ""
		t.tokenExpiry = time.Time{}
	}
	t.mu.Unlock()
}

func (t *GmailAPITransport) getAccessToken(ctx context.Context, forceRefresh bool) (string, bool, error) {
	t.mu.Lock()
	if !forceRefresh && t.accessToken != "" && t.now().Add(gmailTokenRefreshBuffer).Before(t.tokenExpiry) {
		tok := t.accessToken
		t.mu.Unlock()
		return tok, true, nil
	}
	t.mu.Unlock()

	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(t.cfg.GmailClientID))
	form.Set("client_secret", strings.TrimSpace(t.cfg.GmailClientSecret))
	form.Set("refresh_token", strings.TrimSpace(t.cfg.GmailRefreshToken))
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", false, NewPermanentError(fmt.Errorf("build gmail oauth token request: %w", err))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := t.httpClient.Do(req) // #nosec G107 -- tokenURL validated via config.LoadAPI
	if err != nil {
		return "", false, fmt.Errorf("gmail oauth token request failed: %w", sanitizeTransportErr(err, t.cfg))
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxGmailResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, classifyOAuthTokenError(resp.StatusCode, body)
	}

	var tokenRes struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenRes); err != nil || strings.TrimSpace(tokenRes.AccessToken) == "" {
		return "", false, errors.New("gmail oauth token response missing access_token")
	}

	expiresIn := time.Duration(tokenRes.ExpiresIn) * time.Second
	if expiresIn <= 0 {
		expiresIn = 55 * time.Minute
	}

	t.mu.Lock()
	t.accessToken = strings.TrimSpace(tokenRes.AccessToken)
	t.tokenExpiry = t.now().Add(expiresIn)
	tok := t.accessToken
	t.mu.Unlock()

	return tok, false, nil
}

func (t *GmailAPITransport) postSend(ctx context.Context, accessToken, rawBase64URL string) (int, error) {
	payload, err := json.Marshal(struct {
		Raw string `json:"raw"`
	}{Raw: rawBase64URL})
	if err != nil {
		return 0, NewPermanentError(fmt.Errorf("marshal gmail send payload: %w", err))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.sendURL, bytes.NewReader(payload))
	if err != nil {
		return 0, NewPermanentError(fmt.Errorf("build gmail send request: %w", err))
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.httpClient.Do(req) // #nosec G107 -- sendURL validated via config.LoadAPI
	if err != nil {
		return 0, fmt.Errorf("gmail api send request failed: %w", sanitizeTransportErr(err, t.cfg))
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxGmailResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}

	return resp.StatusCode, classifyGmailSendError(resp.StatusCode, body)
}

func classifyOAuthTokenError(status int, body []byte) error {
	var parsed struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	code := SanitizeHeaderValue(parsed.Error)

	var base error
	if code != "" {
		base = fmt.Errorf("gmail oauth token refresh failed (http %d, %s)", status, code)
	} else {
		base = fmt.Errorf("gmail oauth token refresh failed (http %d)", status)
	}

	if status == http.StatusTooManyRequests || status >= 500 {
		return base
	}
	return NewPermanentError(base)
}

func classifyGmailSendError(status int, body []byte) error {
	var parsed struct {
		Error struct {
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)

	reason := SanitizeHeaderValue(parsed.Error.Status)
	if len(parsed.Error.Errors) > 0 && strings.TrimSpace(parsed.Error.Errors[0].Reason) != "" {
		reason = SanitizeHeaderValue(parsed.Error.Errors[0].Reason)
	}

	var base error
	if reason != "" {
		base = fmt.Errorf("gmail api send failed (http %d, %s)", status, reason)
	} else {
		base = fmt.Errorf("gmail api send failed (http %d)", status)
	}

	if status == http.StatusTooManyRequests || status >= 500 {
		return base
	}
	return NewPermanentError(base)
}

func writeQuotedPrintable(w io.Writer, content string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := io.WriteString(qp, content); err != nil {
		_ = qp.Close()
		return err
	}
	return qp.Close()
}
