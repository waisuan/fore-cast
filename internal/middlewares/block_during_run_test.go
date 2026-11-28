package middlewares_test

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"

	appctx "github.com/waisuan/alfred/internal/context"
	"github.com/waisuan/alfred/internal/middlewares"
	"github.com/waisuan/alfred/internal/preset"
)

func TestBlockDuringRun(t *testing.T) {
	t.Parallel()
	running := func(ago time.Duration) *preset.Preset {
		return &preset.Preset{
			LastRunStatus: string(preset.RunStatusRunning),
			LastRunAt:     sql.NullTime{Time: time.Now().Add(-ago), Valid: true},
		}
	}
	cases := []struct {
		name string
		p    *preset.Preset
		err  error
		want int
	}{
		{"live run blocks", running(time.Minute), nil, http.StatusConflict},
		{"stale running row passes", running(time.Hour), nil, http.StatusOK},
		{"finished run passes", &preset.Preset{LastRunStatus: string(preset.RunStatusSuccess)}, nil, http.StatusOK},
		{"no preset passes", nil, nil, http.StatusOK},
		{"db error passes", nil, errors.New("db down"), http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			svc := preset.NewMockService(gomock.NewController(t))
			svc.EXPECT().GetPreset("alice").Return(c.p, c.err)

			h := middlewares.BlockDuringRun(svc)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/slots", nil)
			req = req.WithContext(appctx.WithUser(req.Context(), &appctx.User{UserName: "alice"}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			assert.Equal(t, c.want, rec.Code)
		})
	}
}
