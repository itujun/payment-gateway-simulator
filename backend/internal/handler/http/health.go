package httphandler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type healthResponse struct {
	Status string `json:"status"`
}

// health menjawab apakah proses API hidup. Pengecekan PostgreSQL dan Redis menyusul di T0.4.
func health(c *gin.Context) {
	c.JSON(http.StatusOK, healthResponse{Status: "OK"})
}
