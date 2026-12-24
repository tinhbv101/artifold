package live

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"

	"teampages/internal/i18n"
)

// SetUserLang lets error replies speak the writer's interface language; call it before serving.
func (s *Server) SetUserLang(f func(ctx context.Context, userID int64) (string, error)) {
	s.userLang = f
}

// say translates a reply message for the member, or for a signed-out reader by Accept-Language.
func (s *Server) say(r *http.Request, userID int64, msg string) string {
	if userID <= 0 {
		return i18n.LocalizeText(msg, i18n.FromAcceptLanguage(r.Header.Get("Accept-Language")))
	}
	if s.userLang == nil {
		return msg
	}
	lang, err := s.userLang(r.Context(), userID)
	if err != nil {
		log.Printf("live: language of user %d: %v", userID, err)
	}
	return i18n.LocalizeText(msg, lang)
}

// sayFields translates a form reply's error and its message per question, and shows its note after the confirmation.
func (s *Server) sayFields(r *http.Request, userID int64, reply map[string]any) map[string]any {
	out := maps.Clone(reply)
	if msg, ok := reply["error"].(string); ok {
		out["error"] = s.say(r, userID, msg)
	}
	if fields, ok := reply["fields"].(map[string]string); ok {
		said := make(map[string]string, len(fields))
		for id, msg := range fields {
			said[id] = s.say(r, userID, msg)
		}
		out["fields"] = said
	}
	if note, ok := reply["note"].(string); ok {
		out["confirm"] = fmt.Sprintf("%v (%s)", reply["confirm"], s.say(r, userID, note))
	}
	return out
}
