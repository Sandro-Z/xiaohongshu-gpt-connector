package xiaohongshu

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCollectFilters(t *testing.T) {
	t.Run("只展开非空字段", func(t *testing.T) {
		pending, err := collectFilters([]FilterOption{{
			NoteType:    "图文",
			PublishTime: "一天内",
		}})
		require.NoError(t, err)
		require.Equal(t, []pendingFilter{
			{group: "笔记类型", option: "图文"},
			{group: "发布时间", option: "一天内"},
		}, pending)
	})

	t.Run("五个字段全给", func(t *testing.T) {
		pending, err := collectFilters([]FilterOption{{
			SortBy:      "最新",
			NoteType:    "视频",
			PublishTime: "一周内",
			SearchScope: "已关注",
			Location:    "同城",
		}})
		require.NoError(t, err)
		require.Len(t, pending, 5)
		require.Equal(t, pendingFilter{group: "排序依据", option: "最新"}, pending[0])
		require.Equal(t, pendingFilter{group: "位置距离", option: "同城"}, pending[4])
	})

	t.Run("全空则无待应用项", func(t *testing.T) {
		pending, err := collectFilters([]FilterOption{{}})
		require.NoError(t, err)
		require.Empty(t, pending)
	})

	t.Run("非法取值在打开页面之前就报错", func(t *testing.T) {
		_, err := collectFilters([]FilterOption{{NoteType: "不存在的类型"}})
		require.Error(t, err)
		// 错误里要带上可选值，调用方才知道该怎么改
		require.Contains(t, err.Error(), "笔记类型")
		require.Contains(t, err.Error(), "图文")
	})

	t.Run("取值不能跨组", func(t *testing.T) {
		// 「视频」是笔记类型的选项，不能当排序依据
		_, err := collectFilters([]FilterOption{{SortBy: "视频"}})
		require.Error(t, err)
		require.Contains(t, err.Error(), "排序依据")
	})
}

// TestFilterGroupsCoverFilterOption 组表必须覆盖 FilterOption 的每个字段，
// 否则以后新增字段会被静默忽略。
func TestFilterGroupsCoverFilterOption(t *testing.T) {
	all := FilterOption{
		SortBy:      "综合",
		NoteType:    "不限",
		PublishTime: "不限",
		SearchScope: "不限",
		Location:    "不限",
	}

	pending, err := collectFilters([]FilterOption{all})
	require.NoError(t, err)
	require.Len(t, pending, 5, "组表漏了 FilterOption 的字段")

	for _, g := range filterGroups {
		require.NotEmpty(t, g.label)
		require.NotEmpty(t, g.allowed, "%s 没有合法取值清单", g.label)
		require.NotNil(t, g.pick, "%s 没有取值函数", g.label)
	}
}

func TestClassifySearchSnapshotFeedShapes(t *testing.T) {
	tests := []struct {
		name  string
		feeds string
	}{
		{name: "direct array", feeds: `[{"id":"direct"}]`},
		{name: "value wrapper", feeds: `{"value":[{"id":"value"}]}`},
		{name: "underscore value wrapper", feeds: `{"_value":[{"id":"underscore"}]}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded := []byte(`{"feeds_present":true,"feeds":` + test.feeds + `}`)
			outcome, err := classifySearchSnapshot(encoded)
			require.NoError(t, err)
			require.Equal(t, searchOutcomeReady, outcome.kind)
			var feeds []map[string]any
			require.NoError(t, json.Unmarshal(outcome.feedsJSON, &feeds))
			require.Len(t, feeds, 1)
			require.NotEmpty(t, outcome.fingerprint)
		})
	}
}

func TestClassifySearchSnapshotTerminalStates(t *testing.T) {
	tests := []struct {
		name      string
		encoded   string
		want      searchOutcomeKind
		retryable bool
	}{
		{
			name:    "confirmed empty array",
			encoded: `{"feeds_present":true,"feeds":[],"empty_confirmed":true}`,
			want:    searchOutcomeEmpty,
		},
		{
			name:    "empty array still loading",
			encoded: `{"feeds_present":true,"feeds":[],"loading":true,"document_ready":true}`,
			want:    searchOutcomePending,
		},
		{
			name:    "stable empty candidate",
			encoded: `{"feeds_present":true,"feeds":[],"loading":false,"document_ready":true}`,
			want:    searchOutcomeEmptyCandidate,
		},
		{
			name:    "state not hydrated",
			encoded: `{"feeds_present":false,"document_ready":true}`,
			want:    searchOutcomePending,
		},
		{
			name:    "authentication required",
			encoded: `{"auth_required":true}`,
			want:    searchOutcomeAuthRequired,
		},
		{
			name:      "verification risk control",
			encoded:   `{"risk_control":"verification"}`,
			want:      searchOutcomeRiskControl,
			retryable: false,
		},
		{
			name:      "frequency risk control",
			encoded:   `{"risk_control":"frequency"}`,
			want:      searchOutcomeRiskControl,
			retryable: true,
		},
		{
			name:      "explicit frontend error",
			encoded:   `{"frontend_error":"加载失败"}`,
			want:      searchOutcomeFrontendError,
			retryable: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outcome, err := classifySearchSnapshot([]byte(test.encoded))
			require.NoError(t, err)
			require.Equal(t, test.want, outcome.kind)
			require.Equal(t, test.retryable, outcome.retryable)
		})
	}
}

func TestWaitForSearchOutcomeConfirmsEmpty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	outcome, err := waitForSearchOutcome(ctx, time.Millisecond, 0, "", func() (searchOutcome, error) {
		return searchOutcome{kind: searchOutcomeEmptyCandidate, feedsJSON: json.RawMessage(`[]`)}, nil
	})
	require.NoError(t, err)
	require.Equal(t, searchOutcomeEmpty, outcome.kind)
}

func TestWaitForSearchOutcomeWaitsForChangedFeeds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	probes := 0
	outcome, err := waitForSearchOutcome(ctx, time.Millisecond, time.Second, "same", func() (searchOutcome, error) {
		probes++
		if probes < 3 {
			return searchOutcome{kind: searchOutcomeReady, fingerprint: "same"}, nil
		}
		return searchOutcome{kind: searchOutcomeReady, fingerprint: "changed"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "changed", outcome.fingerprint)
	require.GreaterOrEqual(t, probes, 3)
}

func TestWaitForSearchOutcomeTimesOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	_, err := waitForSearchOutcome(ctx, time.Millisecond, time.Second, "", func() (searchOutcome, error) {
		return searchOutcome{kind: searchOutcomePending}, nil
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestSearchErrorContainsStructuredFields(t *testing.T) {
	err := NewSearchError(SearchCodeStateTimeout, "state_ready", "request-123", true, "timeout", context.DeadlineExceeded)
	var encoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(err.Error()), &encoded))
	require.Equal(t, SearchCodeStateTimeout, encoded["code"])
	require.Equal(t, "state_ready", encoded["stage"])
	require.Equal(t, "request-123", encoded["request_id"])
	require.Equal(t, true, encoded["retryable"])
}

func TestRedactSearchHTMLAndPrivateFiles(t *testing.T) {
	keyword := "咖啡 test"
	html := `<script>window.x={"xsecToken":"secret-token","cookie":"session=value"}</script>` +
		`<a href="/search?keyword=` + keyword + `&xsec_token=query-secret">` + keyword + `</a>`
	redacted := redactSearchHTML(html, keyword)
	require.NotContains(t, redacted, keyword)
	require.NotContains(t, redacted, "secret-token")
	require.NotContains(t, redacted, "session=value")
	require.NotContains(t, redacted, "query-secret")

	path := filepath.Join(t.TempDir(), "private.json")
	require.NoError(t, writePrivateFile(path, []byte(`{}`)))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
