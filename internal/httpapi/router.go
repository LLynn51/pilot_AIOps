package httpapi

import "github.com/gin-gonic/gin"

type liveStatus struct {
	Status string `json:"status"`
}

// NewRouter wires the HTTP surface that is currently implemented.
func NewRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)

	router := gin.New()
	router.Use(gin.Recovery())

	api := router.Group("/api/v1")
	api.GET("/health/live", func(c *gin.Context) {
		OK(c, "service is alive", liveStatus{Status: "ok"})
	})

	return router
}
