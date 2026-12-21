// Hand-written (not generated).

package finatic

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the Finatic production API.
const DefaultBaseURL = "https://api.finatic.dev"

// Environment selects live or sandbox data (X-Finatic-Environment). Broker
// paper/sim accounts stay live; sandbox is Finatic synthetic data
// (fntc_sandbox_ keys).
type Environment string

const (
	EnvironmentLive    Environment = "live"
	EnvironmentSandbox Environment = "sandbox"
)

// Client is the hand-written entry point. Keep it on your backend: it holds the
// company API key.
//
// Generated operations are on Client.API (for example
// Client.API.AccountsAPI.ListPositions). Pass Client.Context(ctx) to them so
// they authenticate with the current session.
type Client struct {
	// API is the generated client. Its HTTP client already sends the
	// X-Finatic-SDK header and retries idempotent requests.
	API *APIClient

	apiKey      string
	environment Environment

	mu        sync.RWMutex
	sessionID string
	companyID string
	userID    string
}

type options struct {
	baseURL     string
	environment Environment
	maxRetries  *int
	timeout     time.Duration
	httpClient  *http.Client
}

// Option configures New.
type Option func(*options)

// WithBaseURL points the client at another API host (default https://api.finatic.dev).
func WithBaseURL(baseURL string) Option { return func(o *options) { o.baseURL = baseURL } }

// WithEnvironment sends X-Finatic-Environment on every request. It overrides
// the environment otherwise inferred from the API key (fntc_sandbox_ keys are
// sandbox) or FINATIC_API_ENVIRONMENT.
func WithEnvironment(env Environment) Option { return func(o *options) { o.environment = env } }

// WithMaxRetries sets retries after the first attempt (default 3, or
// FINATIC_MAX_RETRIES; 0 disables).
func WithMaxRetries(n int) Option { return func(o *options) { o.maxRetries = &n } }

// WithTimeout sets http.Client.Timeout (default none). It is a total limit for
// one call, retries and Retry-After waits included: a Retry-After longer than
// what is left ends the call with a timeout error. Use a context deadline per
// call if you need a different budget.
func WithTimeout(d time.Duration) Option { return func(o *options) { o.timeout = d } }

// WithHTTPClient uses your *http.Client. Its Transport is wrapped (not
// replaced) with the SDK header and retry policy.
func WithHTTPClient(c *http.Client) Option { return func(o *options) { o.httpClient = c } }

// ResolveEnvironment returns the environment to use: an explicit value wins,
// then FINATIC_API_ENVIRONMENT ("live" or "sandbox"), then the API key prefix
// (fntc_sandbox_ means sandbox), otherwise live.
func ResolveEnvironment(apiKey string, explicit Environment) Environment {
	if explicit != "" {
		return explicit
	}
	switch Environment(os.Getenv("FINATIC_API_ENVIRONMENT")) {
	case EnvironmentSandbox:
		return EnvironmentSandbox
	case EnvironmentLive:
		return EnvironmentLive
	}
	if strings.HasPrefix(apiKey, "fntc_sandbox_") {
		return EnvironmentSandbox
	}
	return EnvironmentLive
}

// New returns a server client for the company API key.
func New(apiKey string, opts ...Option) *Client {
	o := options{baseURL: DefaultBaseURL}
	for _, opt := range opts {
		opt(&o)
	}
	retries := DefaultMaxRetries
	if o.maxRetries != nil {
		retries = *o.maxRetries
	} else if env := os.Getenv("FINATIC_MAX_RETRIES"); env != "" {
		if n, err := strconv.Atoi(env); err == nil {
			retries = n
		}
	}
	httpClient := &http.Client{}
	if o.httpClient != nil {
		copied := *o.httpClient
		httpClient = &copied
	}
	if o.timeout > 0 {
		httpClient.Timeout = o.timeout
	}
	httpClient.Transport = NewTransport(httpClient.Transport, retries)

	cfg := NewConfiguration()
	cfg.Servers = ServerConfigurations{{URL: strings.TrimRight(o.baseURL, "/")}}
	cfg.UserAgent = SDKHeaderValue
	cfg.HTTPClient = httpClient
	o.environment = ResolveEnvironment(apiKey, o.environment)
	if o.environment != "" {
		cfg.AddDefaultHeader("X-Finatic-Environment", string(o.environment))
	}
	return &Client{API: NewAPIClient(cfg), apiKey: apiKey, environment: o.environment}
}

// Environment returns the environment the client sends (explicit option,
// FINATIC_API_ENVIRONMENT, then the API key prefix, otherwise live).
func (c *Client) Environment() Environment { return c.environment }

// APIError is an error envelope returned by the API ({"error": {...}}).
type APIError struct {
	StatusCode int
	// Category is one of AUTHENTICATION, AUTHORIZATION, VALIDATION,
	// RATE_LIMITED, REAUTH_REQUIRED, PROVIDER_ERROR, CONFLICT, NOT_FOUND or
	// INTERNAL (shared by every Finatic SDK).
	Category string
	// Code is the API's error code; it defaults to Category.
	Code    string
	Message string
	// Field is the offending request field when the API names one ("" otherwise).
	Field   string
	TraceID string
	Details map[string]interface{}
}

// Retryable reports whether the failed call is worth repeating later: HTTP
// 429, 502, 503 or 504.
func (e *APIError) Retryable() bool { return retryableStatuses[e.StatusCode] }

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "request failed"
	}
	if e.Code != "" {
		msg = e.Code + ": " + msg
	}
	if e.StatusCode != 0 {
		return fmt.Sprintf("finatic: %s (HTTP %d)", msg, e.StatusCode)
	}
	return "finatic: " + msg
}

var errorCategories = map[string]bool{
	"AUTHENTICATION": true, "AUTHORIZATION": true, "VALIDATION": true, "RATE_LIMITED": true,
	"REAUTH_REQUIRED": true, "PROVIDER_ERROR": true, "CONFLICT": true, "NOT_FOUND": true, "INTERNAL": true,
}

var legacyErrorCodes = map[string]string{
	"AUTH_ERROR": "AUTHENTICATION", "ACCESS_DENIED": "AUTHORIZATION", "VALIDATION_ERROR": "VALIDATION",
	"SESSION_NOT_FOUND": "NOT_FOUND", "ACCOUNT_NOT_FOUND": "NOT_FOUND",
}

var reauthRe = regexp.MustCompile(`(?i)reauth|re-authoriz`)
var providerRe = regexp.MustCompile(`(?i)provider|broker`)

func errorCategory(supplied, code, message string, status int) string {
	if errorCategories[supplied] {
		return supplied
	}
	if errorCategories[code] {
		return code
	}
	if c, ok := legacyErrorCodes[code]; ok {
		return c
	}
	switch {
	case reauthRe.MatchString(message):
		return "REAUTH_REQUIRED"
	case providerRe.MatchString(message):
		return "PROVIDER_ERROR"
	}
	switch status {
	case 401:
		return "AUTHENTICATION"
	case 403:
		return "AUTHORIZATION"
	case 404:
		return "NOT_FOUND"
	case 409:
		return "CONFLICT"
	case 422:
		return "VALIDATION"
	case 429:
		return "RATE_LIMITED"
	}
	return "INTERNAL"
}

// buildAPIError is the single place every failed call becomes an *APIError.
// body is the "error" object (nil when the response has none), detail the
// envelope's 422 detail list, traceID the envelope trace id and fallback the
// message used when neither the error object nor the envelope has one.
func buildAPIError(status int, header http.Header, body map[string]interface{}, detail interface{}, traceID, envelopeMessage, fallback string) *APIError {
	str := func(key string) string { v, _ := body[key].(string); return v }
	if status == 0 {
		if v, ok := body["status"].(float64); ok {
			status = int(v)
		}
	}
	msg := str("message")
	if msg == "" {
		msg = envelopeMessage
	}
	if msg == "" {
		msg = fallback
	}
	if traceID == "" {
		traceID = str("trace_id")
	}
	if traceID == "" && header != nil {
		if traceID = strings.TrimSpace(headerValue(header, "X-Trace-Id")); traceID == "" {
			traceID = strings.TrimSpace(headerValue(header, "X-Request-Id"))
		}
	}
	category := errorCategory(str("category"), str("code"), msg, status)
	code := str("code")
	if code == "" {
		code = category
	}
	return &APIError{
		StatusCode: status, Category: category, Code: code, Message: msg,
		Field: errorField(body, detail), TraceID: traceID, Details: body,
	}
}

func respHeader(httpResp *http.Response) http.Header {
	if httpResp == nil {
		return nil
	}
	return httpResp.Header
}

func respStatus(httpResp *http.Response) int {
	if httpResp == nil {
		return 0
	}
	return httpResp.StatusCode
}

func envelopeError(body map[string]interface{}, traceID string, httpResp *http.Response) error {
	return envelopeErrorDetail(body, nil, traceID, httpResp)
}

func envelopeErrorDetail(body map[string]interface{}, detail interface{}, traceID string, httpResp *http.Response) error {
	if body == nil {
		return nil
	}
	return buildAPIError(respStatus(httpResp), respHeader(httpResp), body, detail, traceID, "", "")
}

// asAPIError turns a generated GenericOpenAPIError into an *APIError (error
// envelopes, message-only bodies and non-JSON bodies alike); other errors
// pass through.
func asAPIError(err error, httpResp *http.Response) error {
	var generic *GenericOpenAPIError
	if !errors.As(err, &generic) {
		return err
	}
	var envelope struct {
		Error   map[string]interface{} `json:"error"`
		TraceID string                 `json:"trace_id"`
		Detail  interface{}            `json:"detail"`
		Message string                 `json:"message"`
	}
	_ = json.Unmarshal(generic.Body(), &envelope)
	e := buildAPIError(respStatus(httpResp), respHeader(httpResp), envelope.Error, envelope.Detail,
		envelope.TraceID, envelope.Message, generic.Error())
	if envelope.Error == nil {
		e.Details = map[string]interface{}{"body": string(generic.Body())}
	}
	return e
}

// NewIdempotencyKey returns a fresh random key (22 URL-safe characters) for
// PlaceOrder, ModifyOrder and CancelOrder. Reuse the same key to retry the
// same command.
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		panic("finatic: no randomness for an idempotency key: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (c *Client) apiKeyContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, ContextAPIKeys, map[string]APIKey{"FinaticCompanyApiKey": {Key: c.apiKey}})
}

// Context returns ctx authenticated with the current session, for calling
// generated operations on Client.API directly.
func (c *Client) Context(ctx context.Context) context.Context {
	c.mu.RLock()
	sessionID := c.sessionID
	c.mu.RUnlock()
	keys := map[string]APIKey{"FinaticCompanyApiKey": {Key: c.apiKey}}
	if sessionID != "" {
		keys["FinaticSession"] = APIKey{Key: sessionID}
	}
	return context.WithValue(ctx, ContextAPIKeys, keys)
}

// SessionID returns the current session id ("" before StartSession).
func (c *Client) SessionID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionID
}

// SetSession reuses a session started elsewhere.
func (c *Client) SetSession(sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionID = sessionID
}

// GetToken mints a one-time token (90-second TTL) with the company API key.
// Hand it to a Client SDK (browser or mobile); never send the API key to a
// device.
func (c *Client) GetToken(ctx context.Context) (string, error) {
	resp, httpResp, err := c.API.SessionAPI.InitSession(c.apiKeyContext(ctx)).Execute()
	if err != nil {
		return "", fmt.Errorf("finatic: init session: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return "", envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	success := resp.GetSuccess()
	data := success.GetData()
	if data.OneTimeToken == "" {
		return "", errors.New("finatic: init session returned no one_time_token")
	}
	return data.OneTimeToken, nil
}

// Session is the result of StartSession.
type Session struct {
	SessionID string
	CompanyID string
	// UserID is set only when Authenticated.
	UserID string
	Status SessionStatus
	// Authenticated is true for an active session carrying the
	// server-authoritative user id. Account reads require it.
	Authenticated                     bool
	ProvidedUserIDRejected            bool
	PortalConnectionManagementPending bool
	Raw                               SessionResponseData
}

// StartSession mints a one-time token and starts a session with it. Pass the
// portal user id (from Connect onSuccess or an account.grant.created webhook)
// to start an authenticated session for account reads; pass "" for a
// portal-only session (then call GetPortalURL).
func (c *Client) StartSession(ctx context.Context, userID string) (*Session, error) {
	token, err := c.GetToken(ctx)
	if err != nil {
		return nil, err
	}
	req := c.API.SessionAPI.StartSession(ctx).OneTimeToken(token)
	if userID != "" {
		body := NewSessionStartRequest()
		body.SetUserId(userID)
		req = req.SessionStartRequest(*body)
	}
	resp, httpResp, err := req.Execute()
	if err != nil {
		return nil, fmt.Errorf("finatic: start session: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return nil, envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	success := resp.GetSuccess()
	data := success.GetData()
	if data.SessionId == "" {
		return nil, errors.New("finatic: start session returned no session_id")
	}
	s := &Session{
		SessionID:                         data.SessionId,
		CompanyID:                         data.CompanyId,
		Status:                            data.Status,
		ProvidedUserIDRejected:            data.GetProvidedUserIdRejected(),
		PortalConnectionManagementPending: data.GetPortalConnectionManagementPending(),
		Raw:                               data,
	}
	s.Authenticated = data.Status == SESSIONSTATUS_ACTIVE && data.GetUserId() != ""
	if s.Authenticated {
		s.UserID = data.GetUserId()
	}
	c.mu.Lock()
	c.sessionID, c.companyID, c.userID = s.SessionID, s.CompanyID, s.UserID
	c.mu.Unlock()
	return s, nil
}

// PortalOptions customizes the Connect URL.
type PortalOptions struct {
	// Theme is a preset name ("dark", "light", ...).
	Theme string
	// CustomTheme is serialized as base64 JSON (theme=custom&themeObject=...).
	CustomTheme map[string]interface{}
	// Brokers limits the list to these broker ids.
	Brokers []string
	// Kind is "broker" or "exchange".
	Kind string
	// AssetClasses filters by asset class (AND).
	AssetClasses []string
	// AssetTypes is an alias of AssetClasses; both are merged (classes first).
	AssetTypes []string
	// Capabilities filters by functional capability (AND).
	Capabilities []string
	// Stage shows brokers in any of "production", "beta", "alpha".
	Stage []string
	// Email prefills the sign-in email.
	Email string
	// Mode is "light" or "dark".
	Mode string
}

// GetPortalURL returns the hosted Connect URL for the current session. Redirect
// the user to it; treat the full URL as a secret.
func (c *Client) GetPortalURL(ctx context.Context, opts PortalOptions) (string, error) {
	sessionID := c.SessionID()
	if sessionID == "" {
		return "", errors.New("finatic: session not started; call StartSession first")
	}
	resp, httpResp, err := c.API.SessionAPI.GetPortalUrl(c.Context(ctx)).SessionId(sessionID).Execute()
	if err != nil {
		return "", fmt.Errorf("finatic: get portal url: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return "", envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	success := resp.GetSuccess()
	data := success.GetData()
	return BuildPortalURL(data.PortalUrl, opts)
}

// BuildPortalURL applies PortalOptions to a portal URL returned by the API.
func BuildPortalURL(portalURL string, opts PortalOptions) (string, error) {
	u, err := url.Parse(portalURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		// The URL is a secret (it carries the session), so it is not quoted.
		return "", errors.New("finatic: invalid portal URL received from API")
	}
	q := u.Query()
	switch {
	case opts.CustomTheme != nil:
		raw, err := json.Marshal(opts.CustomTheme)
		if err != nil {
			return "", fmt.Errorf("finatic: encode custom theme: %w", err)
		}
		q.Set("theme", "custom")
		q.Set("themeObject", base64.StdEncoding.EncodeToString(raw))
	case opts.Theme != "":
		q.Set("theme", opts.Theme)
	}
	if len(opts.Brokers) > 0 {
		raw, _ := json.Marshal(opts.Brokers)
		q.Set("brokers", base64.StdEncoding.EncodeToString(raw))
	}
	if opts.Kind != "" {
		q.Set("type", opts.Kind)
	}
	if classes := dedupe(opts.AssetClasses, opts.AssetTypes); len(classes) > 0 {
		q.Set("asset_classes", strings.Join(classes, ","))
	}
	if caps := dedupe(opts.Capabilities); len(caps) > 0 {
		q.Set("functional_capabilities", strings.Join(caps, ","))
	}
	if stages := dedupe(opts.Stage); len(stages) > 0 {
		q.Set("stage", strings.Join(stages, ","))
	}
	if opts.Email != "" {
		q.Set("email", opts.Email)
	}
	if opts.Mode != "" {
		q.Set("mode", opts.Mode)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func dedupe(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, values := range groups {
		for _, v := range values {
			v = strings.TrimSpace(v)
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}
