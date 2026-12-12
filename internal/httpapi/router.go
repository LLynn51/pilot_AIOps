package httpapi

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"pilot/internal/health"
	webassets "pilot/web"
)

type liveStatus struct {
	Status string `json:"status"`
}

type ChatRoutes struct {
	Chat         gin.HandlerFunc
	GetHistory   gin.HandlerFunc
	ClearHistory gin.HandlerFunc
}

type KnowledgeRoutes struct {
	Upsert         gin.HandlerFunc
	Search         gin.HandlerFunc
	Delete         gin.HandlerFunc
	SearchDetailed gin.HandlerFunc
}

type ObservabilityRoutes struct {
	Middleware   gin.HandlerFunc
	MetricsPath  string
	Metrics      http.Handler
	SearchLogs   gin.HandlerFunc
	Alerts       gin.HandlerFunc
	QueryMetrics gin.HandlerFunc
	Logs         gin.HandlerFunc
	Traces       gin.HandlerFunc
	Overview     gin.HandlerFunc
}

// NewRouter wires the HTTP surface that is currently implemented.
func NewRouter(checker *health.Checker, chatRoutes ChatRoutes, knowledgeRoutes KnowledgeRoutes, observabilityRoutes ObservabilityRoutes) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)

	router := gin.New()
	router.Use(recoveryMiddleware())
	if observabilityRoutes.Middleware != nil {
		router.Use(observabilityRoutes.Middleware)
	}
	if observabilityRoutes.Metrics != nil && observabilityRoutes.MetricsPath != "" {
		router.GET(observabilityRoutes.MetricsPath, gin.WrapH(observabilityRoutes.Metrics))
	}
	router.GET("/", serveIndex)
	router.GET("/app.js", serveAsset("app.js", "text/javascript; charset=utf-8"))
	router.GET("/styles.css", serveAsset("styles.css", "text/css; charset=utf-8"))

	api := router.Group("/api/v1")
	api.GET("/health/live", func(c *gin.Context) {
		OK(c, "service is alive", liveStatus{Status: "ok"})
	})
	api.GET("/health/ready", func(c *gin.Context) {
		report := checker.Report(c.Request.Context())
		if !report.Ready {
			Fail(c, ErrDependencyUnavailable, report)
			return
		}
		OK(c, "service is ready", report)
	})
	api.GET("/health", func(c *gin.Context) {
		OK(c, "health status", checker.Report(c.Request.Context()))
	})
	if chatRoutes.Chat != nil {
		api.POST("/chat", chatRoutes.Chat)
	}
	if chatRoutes.GetHistory != nil {
		api.GET("/chat/history", chatRoutes.GetHistory)
	}
	if chatRoutes.ClearHistory != nil {
		api.DELETE("/chat/history", chatRoutes.ClearHistory)
	}
	if knowledgeRoutes.Upsert != nil {
		api.POST("/knowledge/documents", knowledgeRoutes.Upsert)
	}
	if knowledgeRoutes.Search != nil {
		api.GET("/knowledge/search", knowledgeRoutes.Search)
	}
	if knowledgeRoutes.SearchDetailed != nil {
		api.GET("/knowledge/search/detailed", knowledgeRoutes.SearchDetailed)
	}
	if knowledgeRoutes.Delete != nil {
		api.DELETE("/knowledge/documents/:id", knowledgeRoutes.Delete)
	}
	if observabilityRoutes.SearchLogs != nil {
		api.GET("/observability/logs", observabilityRoutes.SearchLogs)
	}
	for path, handler := range map[string]gin.HandlerFunc{"alerts": observabilityRoutes.Alerts, "metrics": observabilityRoutes.QueryMetrics, "logs": observabilityRoutes.Logs, "traces": observabilityRoutes.Traces, "overview": observabilityRoutes.Overview} {
		if handler != nil {
			api.POST("/observability/"+path, handler)
		}
	}

	router.NoRoute(func(c *gin.Context) {
		if c.Request.Method == http.MethodGet &&
			!strings.HasPrefix(c.Request.URL.Path, "/api/") &&
			strings.Contains(c.GetHeader("Accept"), "text/html") {
			serveIndex(c)
			return
		}
		Fail(c, ErrNotFound, nil)
	})

	return router
}

func serveIndex(c *gin.Context) {
	serveEmbedded(c, "index.html", "text/html; charset=utf-8")
}

func serveAsset(name, contentType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		serveEmbedded(c, name, contentType)
	}
}

func serveEmbedded(c *gin.Context, name, contentType string) {
	contents, err := webassets.Files.ReadFile(name)
	if err != nil {
		slog.Error("read embedded web asset", "name", name, "error", err)
		Fail(c, ErrInternal, nil)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, contentType, contents)
}

func recoveryMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.Error("panic recovered", "panic", recovered)
				if !c.Writer.Written() {
					Fail(c, ErrInternal, nil)
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}
