package ginapp

import (
	"net/http"
	"strings"

	"github.com/BawNer/welsip/benchmarks/frameworks/types"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.ReleaseMode)
}

// NewHandler returns a Gin handler (release mode, no logging/recovery middleware for parity).
func NewHandler() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()

	r.POST("/api/v1/orders", func(c *gin.Context) {
		var in types.CreateOrderInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: err.Error()})
			return
		}
		out := types.ComputeCreateOrder(in)
		c.JSON(http.StatusCreated, out)
	})

	r.GET("/api/v1/orders/:id", func(c *gin.Context) {
		id := c.Param("id")
		if strings.TrimSpace(id) == "" {
			c.JSON(http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: "id is required"})
			return
		}
		out := types.GetOrderByID(id)
		c.JSON(http.StatusOK, out)
	})

	return r
}
