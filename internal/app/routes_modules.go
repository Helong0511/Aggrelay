package app

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest"

	"aggrelay/internal/ratelimit"
)

// appendModuleRoutes 按档位 FeatureSet 追加可选业务域路由与流式路由。
func appendModuleRoutes(d routeDeps, m routeMiddleware, routes, streamRoutes []rest.Route) ([]rest.Route, []rest.Route) {
	limitAPI, permitted, idempotent := m.limitAPI, m.permitted, m.idempotent
	streamRoutes = make([]rest.Route, 0, 4)

	if d.features.Registration {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/auth/register",
				Handler: limitAPI(ratelimit.MiddlewareWithEvents(d.loginLimiter, ratelimit.ClientKey, d.securityRecorder)(d.registrationHandler.Register))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/registrations",
				Handler: permitted("/api/v1/registrations", http.MethodGet, d.registrationHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/registrations/:id/approve",
				Handler: permitted("/api/v1/registrations", http.MethodPost, idempotent(d.registrationHandler.Approve))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/registrations/:id/reject",
				Handler: permitted("/api/v1/registrations", http.MethodPost, idempotent(d.registrationHandler.Reject))},
		)
	}
	if d.features.Files {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files",
				Handler: permitted("/api/v1/files", http.MethodGet, d.filesHandler.List)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/by-hash/:sha256",
				Handler: permitted("/api/v1/files", http.MethodGet, d.filesHandler.LookupByHash)},
			rest.Route{Method: http.MethodDelete, Path: "/api/v1/files/:id",
				Handler: permitted("/api/v1/files", http.MethodDelete, idempotent(d.filesHandler.Delete))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/:id/restore",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(d.filesHandler.Restore))},
		)
		streamRoutes = append(streamRoutes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files",
				Handler: permitted("/api/v1/files", http.MethodPost, d.filesHandler.Upload)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/:id",
				Handler: permitted("/api/v1/files", http.MethodGet, d.filesHandler.Download)},
		)
	}
	if d.features.ChunkedUpload {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/uploads",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(d.uploadHandler.Create))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/uploads/:upload_id",
				Handler: permitted("/api/v1/files", http.MethodGet, d.uploadHandler.Get)},
			rest.Route{Method: http.MethodDelete, Path: "/api/v1/files/uploads/:upload_id",
				Handler: permitted("/api/v1/files", http.MethodDelete, idempotent(d.uploadHandler.Cancel))},
		)
		streamRoutes = append(streamRoutes,
			rest.Route{Method: http.MethodPut, Path: "/api/v1/files/uploads/:upload_id/parts/:index",
				Handler: permitted("/api/v1/files", http.MethodPut, d.uploadHandler.PutPart)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/uploads/:upload_id/complete",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(d.uploadHandler.Complete))},
		)
	}
	if d.features.Tasks {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(d.tasksHandler.Create))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/tasks",
				Handler: permitted("/api/v1/tasks", http.MethodGet, d.tasksHandler.List)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/tasks/:id",
				Handler: permitted("/api/v1/tasks", http.MethodGet, d.tasksHandler.Get)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/receipts",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(d.tasksHandler.SubmitReceipt))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/accept",
				Handler: permitted("/api/v1/tasks/approve", http.MethodPost, idempotent(d.tasksHandler.Accept))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/reject",
				Handler: permitted("/api/v1/tasks/approve", http.MethodPost, idempotent(d.tasksHandler.Reject))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/cancel",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(d.tasksHandler.Cancel))},
		)
	}
	if d.features.Webhooks {
		// 外部回调由签名校验替代 Bearer 认证，租户标识在路径中显式提供。
		routes = append(routes, rest.Route{Method: http.MethodPost, Path: "/api/v1/webhooks/:tenant_id/:provider",
			Handler: limitAPI(d.webhookHandler.Receive)})
	}
	if d.features.Events {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/events",
				Handler: permitted("/api/v1/events", http.MethodGet, d.eventsHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/events/:id/retry",
				Handler: permitted("/api/v1/events", http.MethodPost, idempotent(d.eventsHandler.Retry))},
		)
	}
	if d.features.Notifications {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/notifications",
				Handler: permitted("/api/v1/notifications", http.MethodGet, d.notificationHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/notifications/:id/read",
				Handler: permitted("/api/v1/notifications", http.MethodPost, idempotent(d.notificationHandler.MarkRead))},
		)
	}
	return routes, streamRoutes
}
