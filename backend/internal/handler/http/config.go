package httphandler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// featuresResponse adalah fitur opsional yang menyala di server ini. Frontend memakainya untuk
// menampilkan atau menyembunyikan tombol, tanpa menebak dari 404.
type featuresResponse struct {
	// SimulatedTopup: POST /wallet/topup/simulated terpasang (ENABLE_SIMULATED_TOPUP=true).
	SimulatedTopup bool `json:"simulated_topup" example:"true"`
	// MidtransTopup: POST /wallet/topup terpasang (MIDTRANS_SERVER_KEY terisi).
	MidtransTopup bool `json:"midtrans_topup" example:"true"`
} //	@name	Features

type configResponse struct {
	Features featuresResponse `json:"features"`
} //	@name	AppConfig

// appConfig menangani GET /api/v1/config. features dibuat sekali oleh NewRouter dari nilai yang
// SAMA dengan yang memutuskan route dipasang, jadi jawabannya tidak mungkin berbeda dari kenyataan.
//
//	@Summary		Optional features
//	@Description	Public, no database. Tells the client which optional routes this server has, so the UI can hide buttons instead of guessing from 404. Values only change on restart; cached for 60 seconds.
//	@Tags			config
//	@Produce		json
//	@Success		200	{object}	configResponse
//	@Header			200	{string}	Cache-Control	"public, max-age=60"
//	@Router			/config [get]
func appConfig(features featuresResponse) gin.HandlerFunc {
	body := configResponse{Features: features}
	return func(c *gin.Context) {
		// Bukan data user dan sama untuk semua orang, jadi boleh di-cache browser atau proxy.
		c.Header("Cache-Control", "public, max-age=60")
		c.JSON(http.StatusOK, body)
	}
}
