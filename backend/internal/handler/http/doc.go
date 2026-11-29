// Package httphandler berisi handler Gin beserta DTO request dan response.
// Namanya bukan http supaya tidak bentrok dengan net/http.
//
// Komentar @ di bawah adalah info umum dokumentasi API, dibaca swag saat make docs.
// Anotasi tiap route ada di atas handler-nya masing-masing.
//
//	@title						PayWaySim API
//	@version					1.0
//	@description				Payment gateway and e-wallet simulator.
//	@description				Every error uses one JSON shape: {"error": {"code": "...", "message": "..."}}.
//	@description				Rate-limited routes answer 429 RATE_LIMITED with a Retry-After header (seconds).
//	@BasePath					/api/v1
//
//	@securityDefinitions.apikey	BearerAuth
//	@in							header
//	@name						Authorization
//	@description				Access token from /auth/login or /auth/refresh, written as: Bearer <access_token>
//
//	@securityDefinitions.apikey	APIKeyAuth
//	@in							header
//	@name						Authorization
//	@description				Merchant API key from /auth/register/merchant or /merchant/api-key/rotate, written as: Bearer <api_key>. Server-to-server only; never use it in a browser.
package httphandler
