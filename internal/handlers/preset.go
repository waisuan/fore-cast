package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/waisuan/alfred/internal/context"
	"github.com/waisuan/alfred/internal/notify"
	"github.com/waisuan/alfred/internal/preset"
	"github.com/waisuan/alfred/internal/slotutil"
)

// PresetHandler handles /api/v1/preset endpoints.
type PresetHandler struct {
	Service preset.Service
}

// PresetDefaults contains the server-side default values for preset fields.
type PresetDefaults struct {
	Course           string `json:"course"`
	Cutoff           string `json:"cutoff"`
	RetryInterval    string `json:"retry_interval"`
	MinRetryInterval string `json:"min_retry_interval"`
	Timeout          string `json:"timeout"`
	MinTimeout       string `json:"min_timeout"`
	BookingOpen      string `json:"booking_open"`
}

// PresetResponse is the JSON response for GET /api/v1/preset.
type PresetResponse struct {
	UserName            string         `json:"user_name"`
	Course              string         `json:"course"`
	Cutoff              string         `json:"cutoff"`
	RetryInterval       string         `json:"retry_interval"`
	Timeout             string         `json:"timeout"`
	BookingOpen         string         `json:"booking_open"`
	NtfyTopic           string         `json:"ntfy_topic"`
	EnableNotifications bool           `json:"enable_notifications"`
	Enabled             bool           `json:"enabled"`
	Defaults            PresetDefaults `json:"defaults"`
	LastRunStatus       string         `json:"last_run_status"`
	LastRunMessage      string         `json:"last_run_message"`
	LastRunAt           *string        `json:"last_run_at"`
	// Temporary course override.
	OverrideCourse string  `json:"override_course"`
	OverrideUntil  *string `json:"override_until"`
	SkipNextRun    bool    `json:"skip_next_run"`
	// AltCourseDays is the list of weekday codes (e.g. ["MON","SAT"]) on which
	// the scheduler will also try to book on the OPPOSITE course in parallel
	// with the primary. Empty disables the feature; suppressed when a course
	// override is active. Omitted from the JSON response when unset (matches
	// the convention used by OverrideUntil / LastRunAt).
	AltCourseDays []string `json:"alt_course_days,omitempty"`
	// LiveSteps is the run log of the current or last scheduler run, streamed while it runs.
	LiveSteps json.RawMessage `json:"live_steps"`
}

// PresetRequest is the JSON body for PUT /api/v1/preset. See preset.Preset for
// the OverrideCourse / OverrideUntil semantics; OverrideUntil must be RFC3339.
type PresetRequest struct {
	Course              string   `json:"course"`
	Cutoff              string   `json:"cutoff"`
	RetryInterval       string   `json:"retry_interval"`
	Timeout             string   `json:"timeout"`
	BookingOpen         string   `json:"booking_open"`
	EnableNotifications *bool    `json:"enable_notifications"`
	Enabled             bool     `json:"enabled"`
	OverrideCourse      string   `json:"override_course"`
	OverrideUntil       *string  `json:"override_until"`
	AltCourseDays       []string `json:"alt_course_days"`
}

// GetPreset handles GET /api/v1/preset.
func (h *PresetHandler) GetPreset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := context.UserFrom(r.Context())
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	defaults := PresetDefaults{
		Course:           "Auto (by day of week)",
		Cutoff:           preset.DefaultCutoff,
		RetryInterval:    preset.DefaultRetryInterval,
		MinRetryInterval: preset.MinRetryInterval,
		Timeout:          preset.DefaultTimeout,
		MinTimeout:       preset.MinTimeout,
		BookingOpen:      preset.DefaultBookingOpen,
	}

	existing, err := h.Service.GetPreset(u.UserName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	resp := PresetResponse{Defaults: defaults, LastRunStatus: string(preset.RunStatusIdle), LiveSteps: json.RawMessage(`[]`)}
	if existing == nil {
		resp.UserName = u.UserName
		resp.Cutoff = preset.DefaultCutoff
		resp.RetryInterval = preset.DefaultRetryInterval
		resp.Timeout = preset.DefaultTimeout
		resp.BookingOpen = preset.DefaultBookingOpen
	} else {
		resp.UserName = existing.UserName
		resp.Course = existing.Course.String
		resp.Cutoff = existing.Cutoff
		resp.RetryInterval = existing.RetryInterval
		resp.Timeout = existing.Timeout
		resp.BookingOpen = existing.BookingOpen
		if resp.BookingOpen == "" {
			resp.BookingOpen = preset.DefaultBookingOpen
		}
		resp.NtfyTopic = existing.NtfyTopic.String
		resp.EnableNotifications = existing.NtfyTopic.Valid && existing.NtfyTopic.String != ""
		resp.Enabled = existing.Enabled
		resp.LastRunStatus = existing.LastRunStatus
		resp.LastRunMessage = existing.LastRunMessage
		if len(existing.LiveSteps) > 0 {
			resp.LiveSteps = existing.LiveSteps
		}
		if existing.LastRunAt.Valid {
			t := existing.LastRunAt.Time.Format("2006-01-02T15:04:05Z07:00")
			resp.LastRunAt = &t
		}
		// Hide overrides that have already expired so the UI never shows stale state.
		switch state, course := preset.ResolveOverride(*existing, time.Now()); state {
		case preset.OverrideActive, preset.OverrideOnce:
			resp.OverrideCourse = course
			if existing.OverrideUntil.Valid {
				t := existing.OverrideUntil.Time.Format("2006-01-02T15:04:05Z07:00")
				resp.OverrideUntil = &t
			}
		}
		resp.SkipNextRun = existing.SkipNextRun
		if existing.AltCourseDays.Valid {
			// Re-validate on read: writes go through SerializeWeekdaySet so
			// values are canonical, but defending against manual DB edits /
			// future schema drift means non-UI clients never see junk tokens.
			resp.AltCourseDays = slotutil.CanonicalWeekdayCodes(existing.AltCourseDays.String)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// SavePreset handles PUT /api/v1/preset.
func (h *PresetHandler) SavePreset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := context.UserFrom(r.Context())
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req PresetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}

	existing, err := h.Service.GetPreset(u.UserName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ntfyTopic := resolveNtfyTopic(existing, u.UserName, req.EnableNotifications)

	overrideCourse, overrideUntil, err := parseOverride(req.OverrideCourse, req.OverrideUntil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	altCourseDays, err := parseAltCourseDays(req.AltCourseDays)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// The scheduler fails every night on a bad cutoff or course, so reject them here.
	if _, err := slotutil.ParseCutoff(req.Cutoff); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	course := slotutil.NormalizeCourseCode(req.Course)
	if course != "" && !slotutil.IsClubCourse(course) {
		http.Error(w, "invalid course: use BRC or PLC", http.StatusBadRequest)
		return
	}

	p := preset.Preset{
		UserName:       u.UserName,
		Course:         sql.NullString{String: course, Valid: course != ""},
		Cutoff:         req.Cutoff,
		RetryInterval:  req.RetryInterval,
		Timeout:        req.Timeout,
		BookingOpen:    req.BookingOpen,
		NtfyTopic:      ntfyTopic,
		Enabled:        req.Enabled,
		OverrideCourse: overrideCourse,
		OverrideUntil:  overrideUntil,
		AltCourseDays:  altCourseDays,
	}
	if p.Cutoff == "" {
		p.Cutoff = preset.DefaultCutoff
	}
	if p.RetryInterval == "" {
		p.RetryInterval = preset.DefaultRetryInterval
	} else {
		d, err := time.ParseDuration(p.RetryInterval)
		if err != nil {
			p.RetryInterval = preset.DefaultRetryInterval
		} else if d < preset.MinRetryIntervalDuration {
			p.RetryInterval = preset.MinRetryInterval
		}
	}
	if p.Timeout == "" {
		p.Timeout = preset.DefaultTimeout
	} else if d, err := time.ParseDuration(p.Timeout); err != nil {
		http.Error(w, "invalid timeout: "+p.Timeout, http.StatusBadRequest)
		return
	} else if d < preset.MinTimeoutDuration {
		http.Error(w, "timeout must be at least "+preset.MinTimeout, http.StatusBadRequest)
		return
	}
	if p.BookingOpen == "" {
		p.BookingOpen = preset.DefaultBookingOpen
	} else {
		norm, err := slotutil.NormalizeClockHM(p.BookingOpen)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p.BookingOpen = norm
	}

	if err := h.Service.UpsertPreset(p); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "saved"})
}

// SkipNextRun handles POST and DELETE on /api/v1/preset/skip-next — POST queues
// a one-shot skip for the upcoming scheduler fire; DELETE undoes a queued skip.
func (h *PresetHandler) SkipNextRun(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodDelete:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := context.UserFrom(r.Context())
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost {
		if err := h.Service.RequestSkipNextRun(u.UserName); err != nil {
			if errors.Is(err, preset.ErrSkipNotEnabled) {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "skip_requested"})
		return
	}
	if err := h.Service.ClearSkipNextRun(u.UserName); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "skip_cleared"})
}

// CancelRun handles POST /api/v1/preset/cancel — requests cooperative cancellation of an in-flight scheduler run.
func (h *PresetHandler) CancelRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u := context.UserFrom(r.Context())
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := h.Service.RequestCancelRun(u.UserName); err != nil {
		if errors.Is(err, preset.ErrCancelNotRunning) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "cancel_requested"})
}

// parseOverride validates a course override pair and converts it to nullable
// DB fields. Empty course clears the override. A non-empty course must be a
// known club course; a non-empty until must be RFC3339 and in the future.
func parseOverride(courseRaw string, untilRaw *string) (sql.NullString, sql.NullTime, error) {
	course := slotutil.NormalizeCourseCode(courseRaw)
	if course == "" {
		return sql.NullString{}, sql.NullTime{}, nil
	}
	if !slotutil.IsClubCourse(course) {
		return sql.NullString{}, sql.NullTime{}, fmt.Errorf("invalid override course: use BRC or PLC")
	}
	courseNS := sql.NullString{String: course, Valid: true}
	if untilRaw == nil || strings.TrimSpace(*untilRaw) == "" {
		return courseNS, sql.NullTime{}, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*untilRaw))
	if err != nil {
		return sql.NullString{}, sql.NullTime{}, fmt.Errorf("invalid override_until: use RFC3339 (e.g. 2026-04-29T23:59:59+08:00)")
	}
	if !t.After(time.Now()) {
		return sql.NullString{}, sql.NullTime{}, fmt.Errorf("override_until must be in the future")
	}
	return courseNS, sql.NullTime{Time: t, Valid: true}, nil
}

// maxAltCourseDaysEntries caps the number of request entries we'll accept.
// The natural upper bound is 7 (Mon..Sun); a generous cap leaves room for
// casing/whitespace variants while rejecting nonsense oversized arrays
// before we Join+Parse them.
const maxAltCourseDaysEntries = 32

// parseAltCourseDays validates the requested alt-course weekday list and
// returns its canonical comma-separated storage form. Empty / nil disables the
// feature (NULL in DB). Unknown weekday codes are rejected.
func parseAltCourseDays(raw []string) (sql.NullString, error) {
	if len(raw) == 0 {
		return sql.NullString{}, nil
	}
	if len(raw) > maxAltCourseDaysEntries {
		return sql.NullString{}, fmt.Errorf("alt_course_days has too many entries (got %d, max %d)", len(raw), maxAltCourseDaysEntries)
	}
	set, err := slotutil.ParseWeekdayCodes(strings.Join(raw, ","))
	if err != nil {
		return sql.NullString{}, err
	}
	if len(set) == 0 {
		return sql.NullString{}, nil
	}
	return sql.NullString{String: slotutil.SerializeWeekdaySet(set), Valid: true}, nil
}

// resolveNtfyTopic determines the ntfy topic based on the user's notification
// preference and their existing preset. If enabled and no topic exists yet,
// a new one is generated. If disabled, the topic is cleared. If the flag is
// nil (not sent), the existing topic is preserved.
func resolveNtfyTopic(existing *preset.Preset, userName string, enable *bool) sql.NullString {
	if enable == nil {
		if existing != nil {
			return existing.NtfyTopic
		}
		return sql.NullString{}
	}

	if !*enable {
		return sql.NullString{}
	}

	if existing != nil && existing.NtfyTopic.Valid && existing.NtfyTopic.String != "" {
		return existing.NtfyTopic
	}

	topic := notify.GenerateTopic(userName)
	return sql.NullString{String: topic, Valid: true}
}
