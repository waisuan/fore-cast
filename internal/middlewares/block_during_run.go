package middlewares

import (
	"net/http"
	"time"

	"github.com/waisuan/alfred/internal/context"
	"github.com/waisuan/alfred/internal/preset"
)

// runningStaleAfter treats a "running" status older than this as a crashed run,
// so a stuck row never locks the user out of manual booking.
// shortcut: presets with a timeout above 30m become unblocked mid-run; read the preset timeout if anyone sets one that long.
const runningStaleAfter = 30 * time.Minute

// BlockDuringRun returns 409 while the user's scheduler run is in progress.
// Every club call from the web starts with a fresh club login, and a new login
// invalidates the scheduler's token mid-run. A failed status read lets the request through.
func BlockDuringRun(presets preset.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if u := context.UserFrom(r.Context()); u != nil {
				p, err := presets.GetPreset(u.UserName)
				if err == nil && p != nil && p.LastRunStatus == string(preset.RunStatusRunning) &&
					p.LastRunAt.Valid && time.Since(p.LastRunAt.Time) < runningStaleAfter {
					http.Error(w, "Your auto-booker is running right now. Try again when it finishes, or cancel it first.", http.StatusConflict)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
