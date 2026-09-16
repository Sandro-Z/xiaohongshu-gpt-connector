package main

import (
	"context"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirupsen/logrus"
)

const authenticationRequiredWarning = "⚠️ AUTHENTICATION_REQUIRED: 小红书登录已失效或尚未登录。本次读取操作未执行。请调用 get_login_qrcode 获取二维码，请用户使用小红书 App 扫码，然后再次调用 check_login_status。"

func researchModeEnabled() bool {
	value := strings.TrimSpace(os.Getenv("XHS_RESEARCH_ONLY"))
	return strings.EqualFold(value, "true") || value == "1"
}

func authenticationRequiredResult() *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: authenticationRequiredWarning},
		},
	}
}

func authenticationCheckFailedResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: "⚠️ AUTHENTICATION_CHECK_FAILED: 无法确认小红书登录状态，本次读取操作未执行。请检查服务端的有头浏览器和网络，然后重试 check_login_status。详情: " + err.Error()},
		},
	}
}

func requireResearchLogin(ctx context.Context, appServer *AppServer) *mcp.CallToolResult {
	status, err := appServer.xiaohongshuService.CachedLoginStatus(ctx)
	if err != nil {
		return authenticationCheckFailedResult(err)
	}
	if !status.IsLoggedIn {
		return authenticationRequiredResult()
	}
	return nil
}

// registerResearchTools exposes only the tools needed for search and note reading.
// Every content-bearing call performs an authentication preflight so an expired
// session is returned to the model as a stable, actionable warning.
func registerResearchTools(server *mcp.Server, appServer *AppServer) {
	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "check_login_status",
			Description: "检查小红书登录状态。在本轮第一次搜索或阅读前调用。",
			Annotations: &mcp.ToolAnnotations{Title: "Check Login Status", ReadOnlyHint: true},
		},
		withPanicRecovery("check_login_status", func(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
			return convertToMCPResult(appServer.handleCheckLoginStatus(ctx)), nil, nil
		}),
	)

	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "get_login_qrcode",
			Description: "获取小红书登录二维码。仅在未登录或认证失效时调用一次，并将二维码显示给用户。",
			Annotations: &mcp.ToolAnnotations{Title: "Get Login QR Code", ReadOnlyHint: true},
		},
		withPanicRecovery("get_login_qrcode", func(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
			return convertToMCPResult(appServer.handleGetLoginQrcode(ctx)), nil, nil
		}),
	)

	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "list_feeds",
			Description: "获取小红书首页笔记列表（需要已登录）。",
			Annotations: &mcp.ToolAnnotations{Title: "List Feeds", ReadOnlyHint: true},
		},
		withPanicRecovery("list_feeds", func(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
			if warning := requireResearchLogin(ctx, appServer); warning != nil {
				return warning, nil, nil
			}
			return convertToMCPResult(appServer.handleListFeeds(ctx)), nil, nil
		}),
	)

	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "search_feeds",
			Description: "按关键词搜索小红书笔记（需要已登录），返回阅读详情所需的 feed_id 和 xsec_token。",
			Annotations: &mcp.ToolAnnotations{Title: "Search Feeds", ReadOnlyHint: true},
		},
		withPanicRecovery("search_feeds", func(ctx context.Context, req *mcp.CallToolRequest, args SearchFeedsArgs) (*mcp.CallToolResult, any, error) {
			if warning := requireResearchLogin(ctx, appServer); warning != nil {
				return warning, nil, nil
			}
			return convertToMCPResult(appServer.handleSearchFeeds(ctx, args)), nil, nil
		}),
	)

	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "get_feed_detail",
			Description: "阅读小红书笔记详情、作者、图片、互动数据和评论。feed_id 与 xsec_token 必须来自同一条搜索结果。",
			Annotations: &mcp.ToolAnnotations{Title: "Get Feed Detail", ReadOnlyHint: true},
		},
		withPanicRecovery("get_feed_detail", func(ctx context.Context, req *mcp.CallToolRequest, args FeedDetailArgs) (*mcp.CallToolResult, any, error) {
			if warning := requireResearchLogin(ctx, appServer); warning != nil {
				return warning, nil, nil
			}

			argsMap := map[string]interface{}{
				"feed_id":           args.FeedID,
				"xsec_token":        args.XsecToken,
				"load_all_comments": args.LoadAllComments,
			}
			if args.LoadAllComments {
				argsMap["click_more_replies"] = args.ClickMoreReplies
				limit := args.Limit
				if limit <= 0 {
					limit = 20
				}
				argsMap["max_comment_items"] = limit
				replyLimit := args.ReplyLimit
				if replyLimit <= 0 {
					replyLimit = 10
				}
				argsMap["max_replies_threshold"] = replyLimit
				if args.ScrollSpeed != "" {
					argsMap["scroll_speed"] = args.ScrollSpeed
				}
			}
			return convertToMCPResult(appServer.handleGetFeedDetail(ctx, argsMap)), nil, nil
		}),
	)

	mcp.AddTool(server,
		&mcp.Tool{
			Name:        "user_profile",
			Description: "读取搜索结果中某位作者的小红书主页和公开笔记（需要已登录）。",
			Annotations: &mcp.ToolAnnotations{Title: "User Profile", ReadOnlyHint: true},
		},
		withPanicRecovery("user_profile", func(ctx context.Context, req *mcp.CallToolRequest, args UserProfileArgs) (*mcp.CallToolResult, any, error) {
			if warning := requireResearchLogin(ctx, appServer); warning != nil {
				return warning, nil, nil
			}
			argsMap := map[string]interface{}{
				"user_id":    args.UserID,
				"xsec_token": args.XsecToken,
				"tab":        args.Tab,
			}
			return convertToMCPResult(appServer.handleUserProfile(ctx, argsMap)), nil, nil
		}),
	)

	logrus.Info("Registered 6 read-only Xiaohongshu research tools")
}
