package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const errEmptySelector = "browser: selector must not be empty"

// CDPDriver implements Driver and TextExtractor over Chrome DevTools Protocol using go-rod.
type CDPDriver struct {
	cfg        config.BrowserConfig
	httpClient *http.Client

	mu       sync.Mutex
	closed   bool
	browser  *rod.Browser
	page     *rod.Page
	launcher *launcher.Launcher
}

// NewCDPDriver creates a lazy-initializing CDPDriver configured by cfg.
func NewCDPDriver(cfg config.BrowserConfig) *CDPDriver {
	if cfg.CDPPort <= 0 {
		cfg.CDPPort = constants.DefaultCDPPort
	}
	probeTimeout := time.Duration(constants.DefaultCDPProbeTimeoutMs) * time.Millisecond
	return &CDPDriver{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: probeTimeout,
		},
	}
}

// Open navigates the active browser page to rawURL after validating and normalizing it.
func (d *CDPDriver) Open(ctx context.Context, rawURL string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	targetURL, err := normalizeURL(rawURL)
	if err != nil {
		return err
	}
	page, err := d.ensurePage(ctx)
	if err != nil {
		return err
	}
	scoped := page.Context(ctx)
	if err := scoped.Navigate(targetURL); err != nil {
		return fmt.Errorf("browser: navigate %s: %w", targetURL, err)
	}
	if err := scoped.WaitLoad(); err != nil {
		return fmt.Errorf("browser: wait load %s: %w", targetURL, err)
	}
	return nil
}

// Click clicks the first DOM element matching selector on the active page.
func (d *CDPDriver) Click(ctx context.Context, selector string) error {
	el, err := d.resolveElement(ctx, selector)
	if err != nil {
		return err
	}
	if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Errorf("browser: click %q: %w", strings.TrimSpace(selector), err)
	}
	return nil
}

// Type focuses and types text into the first DOM element matching selector.
func (d *CDPDriver) Type(ctx context.Context, selector, text string) error {
	el, err := d.resolveElement(ctx, selector)
	if err != nil {
		return err
	}
	if err := el.Input(text); err != nil {
		return fmt.Errorf("browser: type into %q: %w", strings.TrimSpace(selector), err)
	}
	return nil
}

// ExtractText returns the visible text of the first DOM element matching selector.
func (d *CDPDriver) ExtractText(ctx context.Context, selector string) (string, error) {
	el, err := d.resolveElement(ctx, selector)
	if err != nil {
		return "", err
	}
	text, err := el.Text()
	if err != nil {
		return "", fmt.Errorf("browser: extract text %q: %w", strings.TrimSpace(selector), err)
	}
	return text, nil
}

// Close releases browser resources. If CDPDriver attached to a pre-existing Chrome
// instance, it leaves that Chrome process running and only closes the managed tab.
// If CDPDriver launched Chrome itself, it closes the browser and cleans up the launcher.
func (d *CDPDriver) Close() error {
	d.mu.Lock()
	d.closed = true
	b := d.browser
	p := d.page
	l := d.launcher
	d.page = nil
	d.browser = nil
	d.launcher = nil
	d.mu.Unlock()

	if l != nil {
		return closeManaged(b, l)
	}
	return closeAttached(p)
}

func closeManaged(b *rod.Browser, l *launcher.Launcher) error {
	var err error
	if b != nil {
		if closeErr := b.Close(); closeErr != nil {
			err = fmt.Errorf("browser: close managed browser: %w", closeErr)
		}
	}
	l.Cleanup()
	return err
}

func closeAttached(p *rod.Page) error {
	if p == nil {
		return nil
	}
	if err := p.Close(); err != nil {
		return fmt.Errorf("browser: close attached page: %w", err)
	}
	return nil
}

func (d *CDPDriver) resolveElement(ctx context.Context, selector string) (*rod.Element, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(selector)
	if trimmed == "" {
		return nil, errors.New(errEmptySelector)
	}
	page, err := d.ensurePage(ctx)
	if err != nil {
		return nil, err
	}
	el, err := page.Context(ctx).Element(trimmed)
	if err != nil {
		return nil, fmt.Errorf("browser: find element %q: %w", trimmed, err)
	}
	return el.Context(ctx), nil
}

func (d *CDPDriver) ensurePage(ctx context.Context) (*rod.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, errors.New("browser: driver is closed")
	}
	if d.page != nil {
		page := d.page
		d.mu.Unlock()
		return page, nil
	}
	d.mu.Unlock()

	wsURL, managedLauncher, err := d.connectOrLaunch(ctx)
	if err != nil {
		return nil, err
	}

	b := rod.New().ControlURL(wsURL)
	if err := b.Context(ctx).Connect(); err != nil {
		cleanupUncommitted(nil, nil, managedLauncher)
		return nil, fmt.Errorf("browser: connect cdp: %w", err)
	}

	page, err := b.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		cleanupUncommitted(b, nil, managedLauncher)
		return nil, fmt.Errorf("browser: create page: %w", err)
	}

	return d.commitPage(b, page, managedLauncher)
}

func (d *CDPDriver) commitPage(b *rod.Browser, page *rod.Page, l *launcher.Launcher) (*rod.Page, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.closed {
		cleanupUncommitted(b, page, l)
		return nil, errors.New("browser: driver is closed")
	}
	if d.page != nil {
		cleanupUncommitted(b, page, l)
		return d.page, nil
	}

	d.browser = b
	d.page = page
	d.launcher = l
	return d.page, nil
}

func cleanupUncommitted(b *rod.Browser, page *rod.Page, l *launcher.Launcher) {
	if l != nil {
		_ = closeManaged(b, l)
		return
	}
	_ = closeAttached(page)
}

func (d *CDPDriver) connectOrLaunch(ctx context.Context) (string, *launcher.Launcher, error) {
	endpoint := fmt.Sprintf("http://%s:%d", constants.DefaultCDPHost, d.cfg.CDPPort)
	probeTimeout := time.Duration(constants.DefaultCDPProbeTimeoutMs) * time.Millisecond
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	if wsURL, err := resolveDebuggerURL(probeCtx, endpoint, d.httpClient); err == nil {
		return wsURL, nil, nil
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}

	l := launcher.New().Context(ctx).Headless(d.cfg.Headless)
	wsURL, err := l.Launch()
	if err != nil {
		l.Cleanup()
		return "", nil, fmt.Errorf("browser: launch chrome: %w", err)
	}
	return wsURL, l, nil
}

type cdpVersionResponse struct {
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func resolveDebuggerURL(ctx context.Context, baseURL string, client *http.Client) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if client == nil {
		client = http.DefaultClient
	}
	versionURL := strings.TrimRight(baseURL, "/") + constants.CDPVersionPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionURL, nil)
	if err != nil {
		return "", fmt.Errorf("browser: build version request: %w", err)
	}

	resp, err := client.Do(req) // #nosec G107 -- local CDP endpoint probe URL
	if err != nil {
		return "", fmt.Errorf("browser: probe cdp version: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("browser: unexpected cdp version status %d", resp.StatusCode)
	}

	var payload cdpVersionResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("browser: decode cdp version: %w", err)
	}
	wsURL := strings.TrimSpace(payload.WebSocketDebuggerURL)
	if wsURL == "" {
		return "", errors.New("browser: missing webSocketDebuggerUrl in version response")
	}
	return wsURL, nil
}

func normalizeURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("browser: url must not be empty")
	}
	if strings.ContainsAny(trimmed, " \t\n\r") {
		return "", errors.New("browser: url must not contain whitespace")
	}
	if needsDefaultScheme(trimmed) {
		trimmed = "https://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("browser: invalid url: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("browser: unsupported url scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", errors.New("browser: url host must not be empty")
	}
	return parsed.String(), nil
}

func needsDefaultScheme(raw string) bool {
	if strings.Contains(raw, "://") {
		return false
	}
	colonIdx := strings.IndexByte(raw, ':')
	if colonIdx == -1 {
		return true
	}
	return colonIdx > 0 && hasNumericPortPrefix(raw[colonIdx+1:])
}

func hasNumericPortPrefix(afterColon string) bool {
	port := afterColon
	if cut := strings.IndexAny(port, "/?#"); cut != -1 {
		port = port[:cut]
	}
	if port == "" {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	return true
}
