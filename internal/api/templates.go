package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/templates"
)

func (a api) listTemplates(*http.Request, auth.User) (int, any, error) {
	return http.StatusOK, map[string]any{"templates": templates.List()}, nil
}
