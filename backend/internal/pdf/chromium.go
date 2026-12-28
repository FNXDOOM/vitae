// Package pdf prints self-contained document HTML with a local Chromium
// executable. It never starts Node.js or contacts the legacy web application.
package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	cdpio "github.com/chromedp/cdproto/io"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	maxHTMLBytes = 28 << 20
	maxPDFBytes  = 16 << 20
	maxRenderers = 2
	maxWaiters   = 16
)

var (
	ErrBrowserUnavailable = errors.New("Chromium is unavailable")
	ErrQueueFull          = errors.New("PDF renderer queue is full")
	ErrHTMLTooLarge       = errors.New("print HTML exceeds 28 MiB")
	ErrPDFTooLarge        = errors.New("PDF exceeds 16 MiB")
	ErrInvalidHTML        = errors.New("print HTML is not a complete document")
)

// Chromium starts one isolated browser per active render. The process and its
// temporary profile are closed before returning, including on cancellation.
type Chromium struct {
	executable string
	timeout    time.Duration
	slots      chan struct{}
	waiting    atomic.Int32
}

// NewChromium validates an explicit executable path. Rendering is optional:
// callers can leave the path empty and omit the pdf.export capability.
func NewChromium(executable string, timeout time.Duration) (*Chromium, error) {
	if os.Geteuid() == 0 {
		return nil, fmt.Errorf("%w: run the sandboxed renderer as an unprivileged user", ErrBrowserUnavailable)
	}
	if !filepath.IsAbs(executable) {
		return nil, fmt.Errorf("%w: configure an absolute executable path", ErrBrowserUnavailable)
	}
	info, err := os.Stat(executable)
	if err != nil || info.IsDir() || goruntime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(executable), ".exe") {
		return nil, fmt.Errorf("%w: executable cannot be opened", ErrBrowserUnavailable)
	}
	if goruntime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("%w: file is not executable", ErrBrowserUnavailable)
	}
	if timeout <= 0 || timeout > 2*time.Minute {
		return nil, fmt.Errorf("%w: render timeout must be between 1ns and 2m", ErrBrowserUnavailable)
	}
	return &Chromium{executable: executable, timeout: timeout, slots: make(chan struct{}, maxRenderers)}, nil
}

func (r *Chromium) acquire(ctx context.Context) error {
	if r.waiting.Add(1) > maxWaiters {
		r.waiting.Add(-1)
		return ErrQueueFull
	}
	defer r.waiting.Add(-1)
	select {
	case r.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Render prints HTML with no script execution and no network or local-file
// access. Only inline CSS, data-fonts and data-images are accepted.
func (r *Chromium) Render(parent context.Context, html []byte) ([]byte, error) {
	if len(html) > maxHTMLBytes {
		return nil, ErrHTMLTooLarge
	}
	trimmed := bytes.TrimSpace(html)
	const prefix, suffix = "<!doctype html>", "</html>"
	if len(trimmed) < len(prefix)+len(suffix) || !bytes.EqualFold(trimmed[:len(prefix)], []byte(prefix)) || !bytes.EqualFold(trimmed[len(trimmed)-len(suffix):], []byte(suffix)) {
		return nil, ErrInvalidHTML
	}
	ctx, timeout := context.WithTimeout(parent, r.timeout)
	defer timeout()
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-r.slots }()
	allocator, closeAllocator := chromedp.NewExecAllocator(ctx,
		append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(r.executable),
			chromedp.Flag("no-sandbox", false),
			chromedp.Flag("disable-background-networking", true),
			chromedp.Flag("disable-component-update", true),
			chromedp.Flag("disable-default-apps", true),
			chromedp.Flag("disable-dev-shm-usage", true),
			chromedp.Flag("disable-sync", true),
			chromedp.Flag("metrics-recording-only", true),
			chromedp.Flag("no-first-run", true),
			chromedp.Flag("js-flags", "--max-old-space-size=128"),
			chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
		)...,
	)
	defer closeAllocator()
	browser, closeBrowser := chromedp.NewContext(allocator)
	defer closeBrowser()
	if err := chromedp.Run(browser); err != nil {
		return nil, fmt.Errorf("%w: start browser", ErrBrowserUnavailable)
	}
	target := chromedp.FromContext(browser).Target
	executorContext := cdp.WithExecutor(ctx, target)

	blocked := make(chan struct{}, 16)
	chromedp.ListenTarget(browser, func(event any) {
		request, ok := event.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func(id fetch.RequestID) {
			_ = fetch.FailRequest(id, "BlockedByClient").Do(executorContext)
		}(request.RequestID)
		if !strings.HasPrefix(request.Request.URL, "data:") {
			select {
			case blocked <- struct{}{}:
			default:
			}
		}
	})
	if err := chromedp.Run(browser, fetch.Enable().WithPatterns([]*fetch.RequestPattern{{URLPattern: "*"}})); err != nil {
		return nil, fmt.Errorf("enable renderer network guard: %w", err)
	}
	body := string(html)
	if err := chromedp.Run(browser, chromedp.Navigate("about:blank")); err != nil {
		return nil, fmt.Errorf("open print page: %w", err)
	}
	tree, err := page.GetFrameTree().Do(executorContext)
	if err != nil {
		return nil, fmt.Errorf("read print frame: %w", err)
	}
	if tree == nil || tree.Frame == nil {
		return nil, errors.New("print frame is unavailable")
	}
	if err := page.SetDocumentContent(tree.Frame.ID, body).Do(executorContext); err != nil {
		return nil, fmt.Errorf("load document markup: %w", err)
	}
	if err := chromedp.Run(browser, chromedp.Evaluate(`(document.body.offsetWidth, document.fonts.ready.then(() => true))`, new(bool), func(p *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
		return p.WithAwaitPromise(true)
	})); err != nil {
		return nil, fmt.Errorf("load document fonts: %w", err)
	}
	select {
	case <-blocked:
		return nil, errors.New("document attempted a forbidden resource request")
	default:
	}

	_, stream, err := page.PrintToPDF().WithPreferCSSPageSize(true).WithPrintBackground(true).
		WithTransferMode(page.PrintToPDFTransferModeReturnAsStream).Do(executorContext)
	if err != nil {
		return nil, fmt.Errorf("print document: %w", err)
	}
	defer func() { _ = cdpio.Close(stream).Do(executorContext) }()
	var output bytes.Buffer
	for {
		data, eof, readErr := cdpio.Read(stream).WithSize(64 * 1024).Do(executorContext)
		if readErr != nil {
			return nil, fmt.Errorf("read PDF: %w", readErr)
		}
		decoded, decodeErr := base64.StdEncoding.DecodeString(data)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode PDF stream: %w", decodeErr)
		}
		if output.Len()+len(decoded) > maxPDFBytes {
			return nil, ErrPDFTooLarge
		}
		_, _ = output.Write(decoded)
		if eof {
			break
		}
	}
	return output.Bytes(), nil
}
