package api

import (
	_ "embed"
	"net/http"
)

// Spec is the OpenAPI 3.1 description of every /api/v1 route.
//
//go:embed openapi.json
var Spec []byte

func serveSpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(Spec)
}
