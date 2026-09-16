package xiaohongshu

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod"
	"github.com/xpzouying/xiaohongshu-mcp/humanize"
)

const (
	SearchCodeBusy             = "SEARCH_BUSY"
	SearchCodeRiskControl      = "SEARCH_RISK_CONTROL"
	SearchCodeAuthRequired     = "SEARCH_AUTH_REQUIRED"
	SearchCodeStateTimeout     = "SEARCH_STATE_TIMEOUT"
	SearchCodeFrontendError    = "SEARCH_FRONTEND_ERROR"
	SearchCodeNavigationFailed = "SEARCH_NAVIGATION_FAILED"
	SearchCodeInteraction      = "SEARCH_INTERACTION_FAILED"
	SearchCodeParseFailed      = "SEARCH_PARSE_FAILED"
	SearchCodeCanceled         = "SEARCH_CANCELED"
	SearchCodeInternal         = "SEARCH_INTERNAL"
	SearchCodeInvalidFilter    = "SEARCH_INVALID_FILTER"
)

const (
	defaultSearchTimeout      = 60 * time.Second
	defaultNavigationTimeout  = 15 * time.Second
	defaultStateTimeout       = 20 * time.Second
	defaultSearchPollInterval = 250 * time.Millisecond
	defaultEmptySettleTime    = 4 * time.Second
	defaultFailureRoot        = "/app/logs/search-failures"
)

// SearchError is deliberately JSON-shaped because both the REST and MCP layers
// currently surface service errors as text. Keeping these fields in Error()
// gives every caller a stable machine-readable failure without changing the
// public response envelopes.
type SearchError struct {
	Code      string `json:"code"`
	Stage     string `json:"stage"`
	RequestID string `json:"request_id"`
	Retryable bool   `json:"retryable"`
	Message   string `json:"message"`
	Cause     error  `json:"-"`
}

func (e *SearchError) Error() string {
	encoded, err := json.Marshal(e)
	if err != nil {
		return fmt.Sprintf("%s at %s (request_id=%s): %s", e.Code, e.Stage, e.RequestID, e.Message)
	}
	return string(encoded)
}

func (e *SearchError) Unwrap() error { return e.Cause }

// NewSearchError lets the service layer use the same error contract for queue
// and browser-start failures that happen before SearchAction owns a page.
func NewSearchError(code, stage, requestID string, retryable bool, message string, cause error) *SearchError {
	return &SearchError{
		Code:      code,
		Stage:     stage,
		RequestID: requestID,
		Retryable: retryable,
		Message:   message,
		Cause:     cause,
	}
}

type SearchTimings struct {
	Queue        time.Duration
	BrowserStart time.Duration
	Navigation   time.Duration
	StateReady   time.Duration
	Parse        time.Duration
}

var fallbackRequestID atomic.Uint64

func NewSearchRequestID() string {
	random := make([]byte, 12)
	if _, err := rand.Read(random); err == nil {
		return hex.EncodeToString(random)
	}
	return fmt.Sprintf("fallback-%d-%d", time.Now().UnixNano(), fallbackRequestID.Add(1))
}

// FilterOption 筛选选项结构体
type FilterOption struct {
	SortBy      string `json:"sort_by,omitempty" jsonschema:"排序依据: 综合|最新|最多点赞|最多评论|最多收藏,默认为'综合'"`
	NoteType    string `json:"note_type,omitempty" jsonschema:"笔记类型: 不限|视频|图文,默认为'不限'"`
	PublishTime string `json:"publish_time,omitempty" jsonschema:"发布时间: 不限|一天内|一周内|半年内,默认为'不限'"`
	SearchScope string `json:"search_scope,omitempty" jsonschema:"搜索范围: 不限|已看过|未看过|已关注,默认为'不限'"`
	Location    string `json:"location,omitempty" jsonschema:"位置距离: 不限|同城|附近,默认为'不限'"`
}

// filterGroup 面板上的一个筛选组：标签是什么、对应入参的哪个字段、允许哪些取值。
//
// 组和选项一律按文本定位，不用序号。面板里同一个选项可能渲染成多个 div.tags
// （数量随视口而变），首项是否重复各组也不一致，下标对不齐。
type filterGroup struct {
	label   string                    // 面板上这一组的标签文本
	pick    func(FilterOption) string // 从入参里取这一组的值
	allowed []string                  // 合法取值；在打开页面之前就能挡掉写错的值
}

var filterGroups = []filterGroup{
	{"排序依据", func(f FilterOption) string { return f.SortBy },
		[]string{"综合", "最新", "最多点赞", "最多评论", "最多收藏"}},
	{"笔记类型", func(f FilterOption) string { return f.NoteType },
		[]string{"不限", "视频", "图文"}},
	{"发布时间", func(f FilterOption) string { return f.PublishTime },
		[]string{"不限", "一天内", "一周内", "半年内"}},
	{"搜索范围", func(f FilterOption) string { return f.SearchScope },
		[]string{"不限", "已看过", "未看过", "已关注"}},
	{"位置距离", func(f FilterOption) string { return f.Location },
		[]string{"不限", "同城", "附近"}},
}

// pendingFilter 一个待应用的筛选项。
type pendingFilter struct {
	group  string // 组标签
	option string // 选项文本
}

// collectFilters 把入参展开成待应用的筛选项，顺便校验取值。
//
// 校验放在这里是为了在打开浏览器之前就挡掉写错的值——否则要等导航、悬停、
// 在面板里找不到之后才能报错，等于为了说一句"你写错了"先向平台发一次请求。
func collectFilters(filters []FilterOption) ([]pendingFilter, error) {
	var pending []pendingFilter

	for _, f := range filters {
		for _, g := range filterGroups {
			value := g.pick(f)
			if value == "" {
				continue
			}
			if !slices.Contains(g.allowed, value) {
				return nil, fmt.Errorf("%s 不支持 %q，可选：%s",
					g.label, value, strings.Join(g.allowed, "、"))
			}
			pending = append(pending, pendingFilter{group: g.label, option: value})
		}
	}

	return pending, nil
}

type SearchActionOption func(*SearchAction)

type SearchAction struct {
	rawPage         *rod.Page
	requestID       string
	timings         *SearchTimings
	failureRoot     string
	debugHTML       bool
	searchTimeout   time.Duration
	navigateTimeout time.Duration
	stateTimeout    time.Duration
	pollInterval    time.Duration
	emptySettle     time.Duration
}

func WithSearchRequest(requestID string, timings *SearchTimings) SearchActionOption {
	return func(action *SearchAction) {
		action.requestID = requestID
		action.timings = timings
	}
}

// WithSearchDiagnostics is exported for deployments that need a different
// mounted log directory. Production defaults remain /app/logs/search-failures.
func WithSearchDiagnostics(root string, debugHTML bool) SearchActionOption {
	return func(action *SearchAction) {
		action.failureRoot = root
		action.debugHTML = debugHTML
	}
}

func withSearchWaitConfig(stateTimeout, pollInterval, emptySettle time.Duration) SearchActionOption {
	return func(action *SearchAction) {
		action.stateTimeout = stateTimeout
		action.pollInterval = pollInterval
		action.emptySettle = emptySettle
	}
}

func NewSearchAction(page *rod.Page, options ...SearchActionOption) *SearchAction {
	action := &SearchAction{
		rawPage:         page,
		requestID:       NewSearchRequestID(),
		timings:         &SearchTimings{},
		failureRoot:     defaultFailureRoot,
		debugHTML:       searchDebugHTMLFromEnv(),
		searchTimeout:   defaultSearchTimeout,
		navigateTimeout: defaultNavigationTimeout,
		stateTimeout:    defaultStateTimeout,
		pollInterval:    defaultSearchPollInterval,
		emptySettle:     defaultEmptySettleTime,
	}
	for _, option := range options {
		option(action)
	}
	if action.requestID == "" {
		action.requestID = NewSearchRequestID()
	}
	if action.timings == nil {
		action.timings = &SearchTimings{}
	}
	return action
}

func (s *SearchAction) Search(ctx context.Context, keyword string, filters ...FilterOption) (feeds []Feed, retErr error) {
	stage := "validation"
	searchURL := makeSearchURL(keyword)

	// This is the last defer registered in the action and therefore runs while
	// the service-owned page and browser are still alive. It also converts any
	// unexpected library panic into the same structured error contract.
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := fmt.Errorf("unexpected search panic: %v", recovered)
			retErr = NewSearchError(SearchCodeInternal, stage, s.requestID, true,
				"搜索内部异常", cause)
		}
		if retErr == nil {
			return
		}

		var searchErr *SearchError
		if !stderrors.As(retErr, &searchErr) {
			searchErr = NewSearchError(SearchCodeInternal, stage, s.requestID, true,
				"搜索失败", retErr)
			retErr = searchErr
		}
		s.captureSearchFailure(keyword, searchURL, searchErr)
	}()

	// Validate before navigation so a typo never generates a platform request.
	pending, err := collectFilters(filters)
	if err != nil {
		return nil, NewSearchError(SearchCodeInvalidFilter, stage, s.requestID, false,
			"搜索筛选参数无效", err)
	}

	searchCtx, cancel := context.WithTimeout(ctx, s.searchTimeout)
	defer cancel()

	stage = "navigation"
	navigationStarted := time.Now()
	navigationCtx, navigationCancel := context.WithTimeout(searchCtx, s.navigateTimeout)
	err = s.rawPage.Context(navigationCtx).Navigate(searchURL)
	navigationCancel()
	if err != nil {
		s.timings.Navigation += time.Since(navigationStarted)
		if ctx.Err() != nil {
			return nil, NewSearchError(SearchCodeCanceled, stage, s.requestID, true,
				"搜索请求在导航时被取消", ctx.Err())
		}
		return nil, NewSearchError(SearchCodeNavigationFailed, stage, s.requestID, true,
			"搜索页导航失败", err)
	}
	humanize.Delay(searchCtx, humanize.AfterNavigate)
	s.timings.Navigation += time.Since(navigationStarted)

	stage = "state_ready"
	stateStarted := time.Now()
	outcome, err := s.waitSearchOutcome(searchCtx, "")
	s.timings.StateReady += time.Since(stateStarted)
	if err != nil {
		return nil, s.stateWaitError(ctx, stage, err)
	}
	if terminalErr := s.outcomeError(stage, outcome); terminalErr != nil {
		return nil, terminalErr
	}
	if outcome.kind == searchOutcomeEmpty {
		return []Feed{}, nil
	}

	if len(pending) > 0 {
		stage = "filters"
		if err := s.applyFilters(searchCtx, pending); err != nil {
			if ctx.Err() != nil {
				return nil, NewSearchError(SearchCodeCanceled, stage, s.requestID, true,
					"搜索请求在应用筛选时被取消", ctx.Err())
			}
			return nil, NewSearchError(SearchCodeInteraction, stage, s.requestID, true,
				"应用搜索筛选失败", err)
		}

		stage = "state_ready"
		stateStarted = time.Now()
		outcome, err = s.waitSearchOutcome(searchCtx, outcome.fingerprint)
		s.timings.StateReady += time.Since(stateStarted)
		if err != nil {
			return nil, s.stateWaitError(ctx, stage, err)
		}
		if terminalErr := s.outcomeError(stage, outcome); terminalErr != nil {
			return nil, terminalErr
		}
		if outcome.kind == searchOutcomeEmpty {
			return []Feed{}, nil
		}
	}

	stage = "parse"
	parseStarted := time.Now()
	if err := json.Unmarshal(outcome.feedsJSON, &feeds); err != nil {
		s.timings.Parse += time.Since(parseStarted)
		return nil, NewSearchError(SearchCodeParseFailed, stage, s.requestID, false,
			"搜索结果解析失败", err)
	}
	feeds = onlyNotes(feeds)
	s.timings.Parse += time.Since(parseStarted)
	return feeds, nil
}

func (s *SearchAction) stateWaitError(parent context.Context, stage string, err error) error {
	if parent.Err() != nil {
		return NewSearchError(SearchCodeCanceled, stage, s.requestID, true,
			"搜索请求在等待页面状态时被取消", parent.Err())
	}
	return NewSearchError(SearchCodeStateTimeout, stage, s.requestID, true,
		"等待搜索终态超时", err)
}

func (s *SearchAction) outcomeError(stage string, outcome searchOutcome) error {
	switch outcome.kind {
	case searchOutcomeAuthRequired:
		return NewSearchError(SearchCodeAuthRequired, stage, s.requestID, false,
			"小红书登录已失效或尚未登录", nil)
	case searchOutcomeRiskControl:
		return NewSearchError(SearchCodeRiskControl, stage, s.requestID, outcome.retryable,
			outcome.message, nil)
	case searchOutcomeFrontendError:
		return NewSearchError(SearchCodeFrontendError, stage, s.requestID, true,
			outcome.message, nil)
	default:
		return nil
	}
}

func (s *SearchAction) applyFilters(ctx context.Context, pending []pendingFilter) error {
	interactionCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	page := s.rawPage.Context(interactionCtx)

	filterButton, err := page.Element(`div.filter`)
	if err != nil {
		return fmt.Errorf("查找筛选按钮失败: %w", err)
	}
	if err := humanize.Hover(filterButton); err != nil {
		return fmt.Errorf("悬停筛选按钮失败: %w", err)
	}
	humanize.Delay(interactionCtx, humanize.BeforeClick)

	if err := waitForPagePredicate(interactionCtx, s.pollInterval, page,
		`() => document.querySelector('div.filter-panel') !== null`); err != nil {
		return fmt.Errorf("等待筛选面板失败: %w", err)
	}

	// ClickNoWait is intentional: the hover panel makes rod's interactability
	// check think the option is covered, even though it is the clickable node.
	for _, pendingFilter := range pending {
		option, err := findFilterOption(page, pendingFilter)
		if err != nil {
			return err
		}
		humanize.Delay(interactionCtx, humanize.BeforeClick)
		if err := humanize.ClickNoWait(option); err != nil {
			return fmt.Errorf("点击筛选选项「%s」失败: %w", pendingFilter.option, err)
		}
	}
	return nil
}

type searchOutcomeKind string

const (
	searchOutcomePending        searchOutcomeKind = "pending"
	searchOutcomeReady          searchOutcomeKind = "ready"
	searchOutcomeEmptyCandidate searchOutcomeKind = "empty_candidate"
	searchOutcomeEmpty          searchOutcomeKind = "empty"
	searchOutcomeAuthRequired   searchOutcomeKind = "auth_required"
	searchOutcomeRiskControl    searchOutcomeKind = "risk_control"
	searchOutcomeFrontendError  searchOutcomeKind = "frontend_error"
)

type searchOutcome struct {
	kind        searchOutcomeKind
	feedsJSON   json.RawMessage
	fingerprint string
	message     string
	retryable   bool
}

type searchPageSnapshot struct {
	FeedsPresent   bool            `json:"feeds_present"`
	Feeds          json.RawMessage `json:"feeds"`
	Loading        *bool           `json:"loading"`
	DocumentReady  bool            `json:"document_ready"`
	EmptyConfirmed bool            `json:"empty_confirmed"`
	AuthRequired   bool            `json:"auth_required"`
	RiskControl    string          `json:"risk_control"`
	FrontendError  string          `json:"frontend_error"`
}

// searchStateJS only observes coarse terminal markers. It never returns body
// text, cookies, or URLs, so state polling cannot leak credentials into logs.
const searchStateJS = `() => {
	const own = (obj, key) => obj != null && Object.prototype.hasOwnProperty.call(obj, key);
	const unwrap = (input) => {
		let value = input;
		for (let i = 0; i < 3 && value && typeof value === 'object' && !Array.isArray(value); i++) {
			if (own(value, 'value')) value = value.value;
			else if (own(value, '_value')) value = value._value;
			else break;
		}
		return value;
	};
	const visible = (element) => {
		if (!element || element.getClientRects().length === 0) return false;
		const style = getComputedStyle(element);
		return style.visibility !== 'hidden' && style.display !== 'none';
	};
	const visibleText = (selectors, pattern) => selectors.some((selector) =>
		Array.from(document.querySelectorAll(selector)).some((element) =>
			visible(element) && pattern.test((element.innerText || element.textContent || '').trim())
		)
	);
	const state = window.__INITIAL_STATE__;
	const search = unwrap(state && state.search) || (state && state.search);
	const feedsPresent = !!search && own(search, 'feeds');
	// Never stringify the Vue ref itself: current pages attach an internal dep
	// graph to it. Serialize only the direct/value/_value array.
	const feeds = feedsPresent ? unwrap(search.feeds) : undefined;
	const rawLoading = search && (search.loading ?? search.isLoading ?? search.feedsLoading);
	const loadingValue = unwrap(rawLoading);
	const loading = typeof loadingValue === 'boolean' ? loadingValue : null;
	const bodyText = (document.body && document.body.innerText || '').slice(0, 30000);
	const riskSelectors = [
		'.captcha-container', '.verify-container', '.security-verify',
		'[class*="captcha"]', '[class*="risk-control"]', '[class*="verify-page"]'
	];

	let riskControl = '';
	if (visibleText(riskSelectors, /安全验证|请完成验证|滑块验证|网络环境存在风险|异常访问/) ||
		(bodyText.length < 2000 && /安全验证|请完成验证|滑块验证|网络环境存在风险|异常访问/.test(bodyText))) {
		riskControl = 'verification';
	} else if (visibleText(riskSelectors, /访问过于频繁|访问频繁|操作频繁|请求频繁|稍后再试/) ||
		(bodyText.length < 2000 && /访问过于频繁|访问频繁|操作频繁|请求频繁|稍后再试/.test(bodyText))) {
		riskControl = 'frequency';
	}

	const loginVisible = Array.from(document.querySelectorAll(
		'.login-container, .login-modal, .reds-login-new, [class*="login-modal"]'
	)).some(visible);
	const authRequired = location.pathname.includes('/login') || loginVisible;

	const rawError = unwrap(search && (search.error ?? search.searchError ?? search.errorMsg));
	let frontendError = '';
	if (typeof rawError === 'string') frontendError = rawError;
	else if (rawError && typeof rawError === 'object') {
		frontendError = String(rawError.message || rawError.msg || rawError.code || '搜索页面返回错误');
	}
	if (!frontendError && visibleText(
		['.search-error', '.error-page', '.network-error', '[class*="error-page"]'],
		/加载失败|请求失败|网络错误|服务异常|重试/
	)) frontendError = '搜索页面显示加载错误';

	const explicitEmpty = visibleText(
		['.search-empty', '.no-result', '.empty', '[class*="no-result"]', '[class*="empty"]'],
		/暂无.*结果|没有找到|无搜索结果|未找到相关/
	);
	const loadedFlag = unwrap(search && (search.loaded ?? search.isLoaded ?? search.searchDone));
	const status = String(unwrap(search && search.status) || '').toLowerCase();
	const stateLoaded = loadedFlag === true || ['success', 'done', 'finished', 'complete', 'completed'].includes(status);

	return JSON.stringify({
		feeds_present: feedsPresent,
		feeds: feeds,
		loading: loading,
		document_ready: document.readyState === 'complete',
		empty_confirmed: explicitEmpty || (stateLoaded && loading === false),
		auth_required: authRequired,
		risk_control: riskControl,
		frontend_error: frontendError.slice(0, 500)
	});
}`

func readSearchOutcome(page *rod.Page) (searchOutcome, error) {
	result, err := page.Eval(searchStateJS)
	if err != nil {
		return searchOutcome{}, err
	}
	return classifySearchSnapshot([]byte(result.Value.Str()))
}

func classifySearchSnapshot(encoded []byte) (searchOutcome, error) {
	var snapshot searchPageSnapshot
	if err := json.Unmarshal(encoded, &snapshot); err != nil {
		return searchOutcome{}, fmt.Errorf("decode search state: %w", err)
	}

	if snapshot.RiskControl != "" {
		message := "搜索页要求安全验证"
		retryable := false
		if snapshot.RiskControl == "frequency" {
			message = "搜索页提示访问频繁，请稍后重试"
			retryable = true
		}
		return searchOutcome{kind: searchOutcomeRiskControl, message: message, retryable: retryable}, nil
	}
	if snapshot.AuthRequired {
		return searchOutcome{kind: searchOutcomeAuthRequired}, nil
	}
	if snapshot.FrontendError != "" {
		return searchOutcome{kind: searchOutcomeFrontendError, message: snapshot.FrontendError, retryable: true}, nil
	}

	feedsJSON, known, err := normalizeFeedsJSON(snapshot.Feeds, snapshot.FeedsPresent)
	if err != nil {
		return searchOutcome{}, err
	}
	if !known {
		return searchOutcome{kind: searchOutcomePending}, nil
	}

	var entries []json.RawMessage
	if err := json.Unmarshal(feedsJSON, &entries); err != nil {
		return searchOutcome{}, fmt.Errorf("decode normalized feeds: %w", err)
	}
	if len(entries) > 0 {
		return searchOutcome{
			kind:        searchOutcomeReady,
			feedsJSON:   feedsJSON,
			fingerprint: feedFingerprint(feedsJSON),
		}, nil
	}
	if snapshot.EmptyConfirmed {
		return searchOutcome{kind: searchOutcomeEmpty, feedsJSON: feedsJSON}, nil
	}
	if snapshot.DocumentReady && (snapshot.Loading == nil || !*snapshot.Loading) {
		return searchOutcome{kind: searchOutcomeEmptyCandidate, feedsJSON: feedsJSON}, nil
	}
	return searchOutcome{kind: searchOutcomePending}, nil
}

func normalizeFeedsJSON(raw json.RawMessage, present bool) (json.RawMessage, bool, error) {
	if !present {
		return nil, false, nil
	}
	trimmed := json.RawMessage(strings.TrimSpace(string(raw)))
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, false, nil
	}
	if trimmed[0] == '[' {
		var valid []json.RawMessage
		if err := json.Unmarshal(trimmed, &valid); err != nil {
			return nil, false, fmt.Errorf("invalid feeds array: %w", err)
		}
		return trimmed, true, nil
	}
	if trimmed[0] != '{' {
		return nil, false, fmt.Errorf("unsupported feeds value: %s", string(trimmed))
	}

	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &wrapper); err != nil {
		return nil, false, fmt.Errorf("invalid feeds wrapper: %w", err)
	}
	for _, key := range []string{"value", "_value"} {
		candidate, exists := wrapper[key]
		if !exists || strings.TrimSpace(string(candidate)) == "null" {
			continue
		}
		return normalizeFeedsJSON(candidate, true)
	}
	return nil, false, nil
}

func feedFingerprint(feedsJSON json.RawMessage) string {
	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(feedsJSON, &entries); err == nil {
		ids := make([]string, 0, len(entries))
		for _, entry := range entries {
			ids = append(ids, entry.ID)
		}
		if joined := strings.Join(ids, "\x00"); strings.Trim(joined, "\x00") != "" {
			return joined
		}
	}
	digest := sha256.Sum256(feedsJSON)
	return hex.EncodeToString(digest[:])
}

func (s *SearchAction) waitSearchOutcome(ctx context.Context, previousFingerprint string) (searchOutcome, error) {
	waitCtx, cancel := context.WithTimeout(ctx, s.stateTimeout)
	defer cancel()
	page := s.rawPage.Context(waitCtx)
	return waitForSearchOutcome(waitCtx, s.pollInterval, s.emptySettle, previousFingerprint,
		func() (searchOutcome, error) { return readSearchOutcome(page) })
}

func waitForSearchOutcome(
	ctx context.Context,
	pollInterval time.Duration,
	emptySettle time.Duration,
	previousFingerprint string,
	probe func() (searchOutcome, error),
) (searchOutcome, error) {
	if pollInterval <= 0 {
		pollInterval = time.Millisecond
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var emptySince time.Time
	var lastErr error
	for {
		outcome, err := probe()
		if err != nil {
			lastErr = err
		} else {
			switch outcome.kind {
			case searchOutcomeReady:
				if previousFingerprint == "" || outcome.fingerprint != previousFingerprint {
					return outcome, nil
				}
				emptySince = time.Time{}
			case searchOutcomeEmpty:
				return outcome, nil
			case searchOutcomeEmptyCandidate:
				if emptySince.IsZero() {
					emptySince = time.Now()
				}
				if time.Since(emptySince) >= emptySettle {
					outcome.kind = searchOutcomeEmpty
					return outcome, nil
				}
			case searchOutcomeAuthRequired, searchOutcomeRiskControl, searchOutcomeFrontendError:
				return outcome, nil
			default:
				emptySince = time.Time{}
			}
		}

		select {
		case <-ctx.Done():
			if lastErr != nil {
				return searchOutcome{}, fmt.Errorf("%w (last state read: %v)", ctx.Err(), lastErr)
			}
			return searchOutcome{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func waitForPagePredicate(ctx context.Context, pollInterval time.Duration, page *rod.Page, expression string) error {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var lastErr error
	for {
		result, err := page.Eval(expression)
		if err == nil && result.Value.Bool() {
			return nil
		}
		if err != nil {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return fmt.Errorf("%w (last predicate error: %v)", ctx.Err(), lastErr)
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// findFilterOption 在筛选面板里定位一个选项：按标签找到组，再在组内按文本找选项。
//
// 全程不用序号。同一个选项在面板里可能渲染成多个 div.tags（数量随视口而变，
// 且首项是否重复各组不一致），下标对不齐；早前用 div.tags:nth-child(N) 会选错项。
// 多份重复的位置尺寸完全相同，取第一个点下去落在同一处。
//
// 作用域必须限定在 div.filter-panel 内且只认 div.tags：页面别处存在同文本的
// 可见元素（顶部频道栏的「图文」「视频」、标签「综合」），放宽会点错地方。
func findFilterOption(page *rod.Page, pf pendingFilter) (*rod.Element, error) {
	groups, err := page.Elements("div.filter-panel div.filters")
	if err != nil {
		return nil, fmt.Errorf("读取筛选面板失败: %w", err)
	}

	for _, group := range groups {
		// 组标签是 div.filters 下的直接子 span
		label, err := group.Element(":scope > span")
		if err != nil {
			continue
		}
		text, err := label.Text()
		if err != nil || strings.TrimSpace(text) != pf.group {
			continue
		}

		options, err := group.Elements("div.tags")
		if err != nil {
			return nil, fmt.Errorf("读取「%s」的选项失败: %w", pf.group, err)
		}

		var available []string
		for _, opt := range options {
			t, err := opt.Text()
			if err != nil {
				continue
			}
			t = strings.TrimSpace(t)
			if t == pf.option {
				return opt, nil
			}
			available = append(available, t)
		}
		return nil, fmt.Errorf("「%s」里没有选项「%s」，页面上是：%s",
			pf.group, pf.option, strings.Join(available, "、"))
	}

	return nil, fmt.Errorf("筛选面板里没有「%s」这一组", pf.group)
}

func makeSearchURL(keyword string) string {

	values := url.Values{}
	values.Set("keyword", keyword)
	values.Set("source", "web_explore_feed")

	//https://www.xiaohongshu.com/search_result?keyword=%25E7%258E%258B%25E5%25AD%2590&source=web_search_result_notes
	//https://www.xiaohongshu.com/search_result?keyword=%25E7%258E%258B%25E5%25AD%2590&source=web_explore_feed
	return fmt.Sprintf("https://www.xiaohongshu.com/search_result?%s", values.Encode())
}
