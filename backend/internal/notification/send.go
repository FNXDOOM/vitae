// Package notification delivers one prepared message to one validated target.
//
// The caller validates channel configuration and allowlists, and decrypts any
// secret. Send never logs, never returns provider text, follows no redirects,
// uses no proxy and retries nothing. TLS certificates are always verified;
// Sender.TLSConfig exists so tests can trust a fixture CA.
package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Delivery outcomes reported by Send.
const (
	StatusSent    = "SENT"    // the target confirmed acceptance
	StatusFailed  = "FAILED"  // the target definitely rejected it, or nothing was sent
	StatusUnknown = "UNKNOWN" // the request may have reached the target; outcome is ambiguous
)

const (
	timeout   = 15 * time.Second
	atLayout  = "2006-01-02T15:04:05.000Z"
	userAgent = "Vitae"
)

// Target is one validated channel destination. WEBHOOK and NTFY carry an
// https URL; EMAIL carries the SMTP host and port. Secret is the decrypted
// webhook signing key, ntfy access token or SMTP password.
type Target struct {
	Kind   string
	URL    string
	Topic  string
	Host   string
	User   string
	From   string
	To     string
	Secret string
	Port   int
}

// Message is one event ready to deliver. At is optional: empty means the send
// time, and any RFC 3339 value is normalised to UTC with milliseconds.
// Preserve the legacy webhook and delivery log field names and order.
type Message struct {
	Event string          `json:"event"`
	Title string          `json:"title"`
	Text  string          `json:"text"`
	Link  *string         `json:"link"`
	At    string          `json:"at"`
	Data  map[string]bool `json:"data"`
}

// Sender uses verified system roots by default. Only RootCAs is read from
// TLSConfig so local fixtures can supply a private trust root.
type Sender struct {
	TLSConfig *tls.Config
}

// ntfyBody is ntfy's JSON publishing payload.
type ntfyBody struct {
	Topic   string `json:"topic"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Click   string `json:"click,omitempty"`
}

// Send delivers msg to target once and reports SENT, FAILED or UNKNOWN.
func (s Sender) Send(ctx context.Context, target Target, msg Message) string {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	now := time.Now().UTC()
	at, ok := normalizeAt(msg.At, now)
	if !ok {
		return StatusFailed
	}
	switch target.Kind {
	case "WEBHOOK":
		return s.sendWebhook(ctx, target, msg, at, now)
	case "NTFY":
		return s.sendNtfy(ctx, target, msg)
	case "EMAIL":
		return s.sendEmail(ctx, target, msg, now)
	default:
		return StatusFailed
	}
}

// normalizeAt returns the UTC millisecond form legacy receivers expect.
func normalizeAt(at string, now time.Time) (string, bool) {
	if at == "" {
		return now.UTC().Format(atLayout), true
	}
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return "", false
	}
	return parsed.UTC().Format(atLayout), true
}

func (s Sender) sendWebhook(ctx context.Context, target Target, msg Message, at string, now time.Time) string {
	if _, ok := httpsURL(target.URL); !ok || !validHeader(msg.Event) {
		return StatusFailed
	}
	data := msg.Data
	if data == nil {
		data = map[string]bool{}
	}
	msg.At, msg.Data = at, data
	body, ok := marshalJSON(msg)
	if !ok {
		return StatusFailed
	}
	headers := http.Header{
		"Content-Type":    {"application/json"},
		"User-Agent":      {userAgent},
		"X-Dossier-Event": {msg.Event},
	}
	if target.Secret != "" {
		headers.Set("X-Dossier-Signature", webhookSignature(target.Secret, body, now.Unix()))
	}
	return s.post(ctx, target.URL, headers, body)
}

// webhookSignature is the Stripe-style header:
// t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">.
func webhookSignature(secret, body string, seconds int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", seconds, body)
	return fmt.Sprintf("t=%d,v1=%x", seconds, mac.Sum(nil))
}

func (s Sender) sendNtfy(ctx context.Context, target Target, msg Message) string {
	u, ok := httpsURL(target.URL)
	if !ok || target.Topic == "" || !validHeader(target.Secret) {
		return StatusFailed
	}
	payload := ntfyBody{Topic: target.Topic, Title: msg.Title, Message: msg.Text}
	if msg.Link != nil && *msg.Link != "" {
		payload.Click = *msg.Link
	}
	body, ok := marshalJSON(payload)
	if !ok {
		return StatusFailed
	}
	headers := http.Header{"Content-Type": {"application/json"}}
	if target.Secret != "" {
		headers.Set("Authorization", "Bearer "+target.Secret)
	}
	// Legacy posts JSON to the server's root, keeping the path of a self-hosted base.
	endpoint := strings.TrimRight(u.String(), "/") + "/"
	return s.post(ctx, endpoint, headers, body)
}

// post sends one HTTPS POST without redirects or retries.
func (s Sender) post(ctx context.Context, rawURL string, headers http.Header, body string) string {
	// A plain io.Reader (not bytes.Reader) leaves GetBody unset, so the transport
	// can never replay the request on its own.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, io.NopCloser(strings.NewReader(body)))
	if err != nil {
		return StatusFailed
	}
	req.Header = headers
	req.ContentLength = int64(len(body))

	// A write error can race with cancellation. Once a connection is handed
	// to the request, conservatively assume the receiver may have seen it.
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	transport := &http.Transport{
		Proxy:              nil,
		TLSClientConfig:    s.tlsConfig(""),
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		if connected.Load() {
			return StatusUnknown
		}
		return StatusFailed
	}
	resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return StatusSent
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout {
		return StatusUnknown
	}
	return StatusFailed
}

func (s Sender) tlsConfig(serverName string) *tls.Config {
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if s.TLSConfig != nil {
		cfg.RootCAs = s.TLSConfig.RootCAs
	}
	return cfg
}

func httpsURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, false
	}
	return u, true
}

// marshalJSON encodes compact JSON without HTML escaping, as JSON.stringify does.
func marshalJSON(v any) (string, bool) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", false
	}
	return strings.TrimSuffix(b.String(), "\n"), true
}

// validHeader rejects values that could break out of a header line.
func validHeader(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] == 0x7f {
			return false
		}
	}
	return true
}

func (s Sender) sendEmail(ctx context.Context, target Target, msg Message, now time.Time) string {
	if target.Host == "" || target.Port < 1 || target.Port > 65535 || target.From == "" || target.To == "" {
		return StatusFailed
	}
	if !validHeader(target.From) || !validHeader(target.To) || !validHeader(msg.Event) {
		return StatusFailed
	}
	data, ok := composeEmail(target, msg, now)
	if !ok {
		return StatusFailed
	}
	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	return s.deliverSMTP(ctx, addr, target, data, implicitTLS(target.Port))
}

// implicitTLS reports whether the port speaks TLS from the first byte, as
// legacy did for 465. Every other port must upgrade with STARTTLS.
func implicitTLS(port int) bool { return port == 465 }

// composeEmail builds a small RFC 5322 text message: title as subject, text
// plus the link on a separate paragraph, and the event as a header.
func composeEmail(target Target, msg Message, now time.Time) ([]byte, bool) {
	subject := strings.NewReplacer("\r", " ", "\n", " ").Replace(msg.Title)
	var b strings.Builder
	b.WriteString("From: " + target.From + "\r\n")
	b.WriteString("To: " + target.To + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("Date: " + now.UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("X-Dossier-Event: " + msg.Event + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")

	body := msg.Text
	if msg.Link != nil && *msg.Link != "" {
		body += "\n\n" + *msg.Link
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded + "\r\n")
	return []byte(b.String()), true
}

// deliverSMTP runs exactly one SMTP transaction and classifies the outcome.
// implicit selects TLS from the first byte (port 465); otherwise STARTTLS is
// mandatory and a server that does not offer it is rejected before any
// credentials or message data are sent.
func (s Sender) deliverSMTP(ctx context.Context, addr string, target Target, data []byte, implicit bool) string {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return StatusFailed
	}
	defer conn.Close()
	raw := conn
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	if implicit {
		tlsConn := tls.Client(conn, s.tlsConfig(target.Host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return StatusFailed
		}
		conn = tlsConn
	}

	c, err := smtp.NewClient(conn, target.Host)
	if err != nil {
		return StatusFailed
	}
	defer c.Close()
	if err := c.Hello("localhost"); err != nil {
		return StatusFailed
	}
	if !implicit {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return StatusFailed
		}
		// StartTLS performs the verified handshake and repeats EHLO itself.
		if err := c.StartTLS(s.tlsConfig(target.Host)); err != nil {
			return StatusFailed
		}
	}
	if target.User != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return StatusFailed
		}
		if err := c.Auth(smtp.PlainAuth("", target.User, target.Secret, target.Host)); err != nil {
			return StatusFailed
		}
	}
	if err := c.Mail(target.From); err != nil {
		return StatusFailed
	}
	if err := c.Rcpt(target.To); err != nil {
		return StatusFailed
	}
	w, err := c.Data()
	if err != nil {
		return StatusFailed
	}
	if _, err := w.Write(data); err != nil {
		// The terminating dot has not been sent, so the server cannot have
		// accepted the message.
		return StatusFailed
	}
	if err := w.Close(); err != nil {
		// A reply from the server is a definite rejection. Any transport
		// failure here happens after the whole message, terminator included,
		// was handed to the connection, so acceptance is ambiguous.
		var reply *textproto.Error
		if errors.As(err, &reply) {
			return StatusFailed
		}
		return StatusUnknown
	}
	// The server confirmed acceptance with 250. Closing without QUIT keeps the
	// result independent of a server that lingers after accepting.
	return StatusSent
}
