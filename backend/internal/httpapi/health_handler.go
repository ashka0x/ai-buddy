package httpapi

import (
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

func health(w http.ResponseWriter, r *http.Request) {
	if err := httpresp.RespondJSON(w, http.StatusOK, map[string]string{"status": "ok"}); err != nil {
		ctxlog.FromContext(r.Context()).Error("write health response", "error", err)
	}
}
