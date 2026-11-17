package httphandler

import (
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apidocs"
	swaggerfiles "github.com/swaggo/files"
	ginswagger "github.com/swaggo/gin-swagger"
)

// apiDocsPath sengaja di luar /api/v1: halaman dokumentasi bukan bagian API yang diberi versi.
const apiDocsPath = "/api/docs"

// apiDocsFile adalah nama file UI yang boleh diminta: satu segmen, tanpa garis miring tambahan.
var apiDocsFile = regexp.MustCompile(`^/[A-Za-z0-9._-]+$`)

// apiDocs menyajikan Swagger UI beserta spec dari internal/apidocs (hasil make docs).
//
// gin-swagger mencatat prefix path aset sekali, dari RequestURI mentah request pertama.
// Request pertama seperti /api/docs/index.html?x=/lain/index.html akan mencatat prefix yang salah,
// lalu semua aset UI 404 sampai server restart. Karena itu nama file diperiksa dulu dan
// RequestURI ditulis ulang tanpa query, sehingga prefix yang tercatat selalu /api/docs/.
func apiDocs() gin.HandlerFunc {
	ui := ginswagger.WrapHandler(swaggerfiles.Handler,
		ginswagger.InstanceName(apidocs.SwaggerInfo.InstanceName()))

	return func(c *gin.Context) {
		file := c.Param("any")
		if file == "/" {
			// 302, bukan 301: browser tidak menyimpan redirect ini, jadi tidak tersesat
			// bila docs dimatikan lagi.
			c.Redirect(http.StatusFound, apiDocsPath+"/index.html")
			return
		}
		if !apiDocsFile.MatchString(file) {
			handleNotFound(c)
			return
		}
		c.Request.RequestURI = apiDocsPath + file
		ui(c)
	}
}
