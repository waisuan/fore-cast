package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/waisuan/alfred/internal/booker"
	"github.com/waisuan/alfred/internal/credentials"
	"github.com/waisuan/alfred/internal/crypto"
	"github.com/waisuan/alfred/internal/deps"
	"github.com/waisuan/alfred/internal/history"
	"github.com/waisuan/alfred/internal/notify"
	"github.com/waisuan/alfred/internal/preset"
	"github.com/waisuan/alfred/internal/runner"
)

// Concrete dates whose weekdays we depend on in tests:
//
//	2026/04/29 → Wednesday (date-based fallback yields PLC)
//	2026/05/02 → Saturday
const (
	wednesdayTxnDate = "2026/04/29"
	saturdayTxnDate  = "2026/05/02"
)

func TestResolveCourseForRun_NoOverride_UsesPresetCourse(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := preset.NewMockService(ctrl)

	p := preset.Preset{UserName: "u", Course: sql.NullString{String: "BRC", Valid: true}}
	course, clear, overrideActive := resolveCourseForRun(svc, p, wednesdayTxnDate, time.Now())
	assert.Equal(t, "BRC", course)
	assert.False(t, clear)
	assert.False(t, overrideActive)
}

func TestResolveCourseForRun_NoOverride_NoPresetCourse_FallsBackToDate(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := preset.NewMockService(ctrl)

	p := preset.Preset{UserName: "u"}
	course, clear, overrideActive := resolveCourseForRun(svc, p, wednesdayTxnDate, time.Now())
	assert.Equal(t, "PLC", course)
	assert.False(t, clear)
	assert.False(t, overrideActive)
}

func TestResolveCourseForRun_OverrideOnce_UsesOverrideAndMarksClear(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := preset.NewMockService(ctrl)

	p := preset.Preset{
		UserName:       "u",
		Course:         sql.NullString{String: "BRC", Valid: true},
		OverrideCourse: sql.NullString{String: "PLC", Valid: true},
	}
	course, clear, overrideActive := resolveCourseForRun(svc, p, wednesdayTxnDate, time.Now())
	assert.Equal(t, "PLC", course)
	assert.True(t, clear, "next-run-only override must be cleared after the run")
	assert.True(t, overrideActive, "once-off override still counts as an active override for fan-out gating")
}

func TestResolveCourseForRun_OverrideActive_UsesOverrideButDoesNotClear(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := preset.NewMockService(ctrl)

	now := time.Now()
	p := preset.Preset{
		UserName:       "u",
		Course:         sql.NullString{String: "BRC", Valid: true},
		OverrideCourse: sql.NullString{String: "PLC", Valid: true},
		OverrideUntil:  sql.NullTime{Time: now.Add(48 * time.Hour), Valid: true},
	}
	course, clear, overrideActive := resolveCourseForRun(svc, p, wednesdayTxnDate, now)
	assert.Equal(t, "PLC", course)
	assert.False(t, clear, "until-bounded override is cleared lazily, not after each run")
	assert.True(t, overrideActive)
}

func TestResolveCourseForRun_OverrideExpired_ClearsImmediatelyAndUsesDefault(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	svc := preset.NewMockService(ctrl)

	svc.EXPECT().ClearCourseOverride("u").Return(nil)

	now := time.Now()
	p := preset.Preset{
		UserName:       "u",
		Course:         sql.NullString{String: "BRC", Valid: true},
		OverrideCourse: sql.NullString{String: "PLC", Valid: true},
		OverrideUntil:  sql.NullTime{Time: now.Add(-time.Hour), Valid: true},
	}
	course, clear, overrideActive := resolveCourseForRun(svc, p, wednesdayTxnDate, now)
	assert.Equal(t, "BRC", course)
	assert.False(t, clear)
	assert.False(t, overrideActive, "expired override does not gate alt-course fan-out")
}

func TestResolveCoursesForRun(t *testing.T) {
	t.Parallel()
	allDaysValid := sql.NullString{String: "MON,TUE,WED,THU,FRI,SAT,SUN", Valid: true}
	tests := []struct {
		name           string
		primary        string
		txnDate        string
		altDays        sql.NullString
		overrideActive bool
		want           []string
	}{
		{
			name:    "altDays NULL -> primary only",
			primary: "BRC",
			txnDate: wednesdayTxnDate,
			altDays: sql.NullString{},
			want:    []string{"BRC"},
		},
		{
			name:    "altDays empty string -> primary only",
			primary: "BRC",
			txnDate: wednesdayTxnDate,
			altDays: sql.NullString{String: "", Valid: true},
			want:    []string{"BRC"},
		},
		{
			name:    "altDays set but today not in set -> primary only",
			primary: "BRC",
			txnDate: wednesdayTxnDate, // Wednesday
			altDays: sql.NullString{String: "SAT,SUN", Valid: true},
			want:    []string{"BRC"},
		},
		{
			name:    "altDays set and today in set -> primary + opposite",
			primary: "BRC",
			txnDate: saturdayTxnDate,
			altDays: sql.NullString{String: "SAT", Valid: true},
			want:    []string{"BRC", "PLC"},
		},
		{
			name:    "altDays set, today in set, primary is PLC -> primary + BRC",
			primary: "PLC",
			txnDate: saturdayTxnDate,
			altDays: sql.NullString{String: "SAT", Valid: true},
			want:    []string{"PLC", "BRC"},
		},
		{
			name:           "override active suppresses alt even on a configured day",
			primary:        "PLC",
			txnDate:        saturdayTxnDate,
			altDays:        allDaysValid,
			overrideActive: true,
			want:           []string{"PLC"},
		},
		{
			name:    "primary lowercased is normalized; alt still resolves",
			primary: "brc",
			txnDate: saturdayTxnDate,
			altDays: allDaysValid,
			want:    []string{"BRC", "PLC"},
		},
		{
			name:    "invalid weekday code in altDays -> conservative primary only",
			primary: "BRC",
			txnDate: saturdayTxnDate,
			altDays: sql.NullString{String: "SAT,XYZ", Valid: true},
			want:    []string{"BRC"},
		},
		{
			name:    "invalid txnDate -> conservative primary only",
			primary: "BRC",
			txnDate: "not-a-date",
			altDays: allDaysValid,
			want:    []string{"BRC"},
		},
		{
			name:    "unknown primary course -> alt undefined -> primary only",
			primary: "FOO",
			txnDate: saturdayTxnDate,
			altDays: allDaysValid,
			want:    []string{"FOO"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveCoursesForRun(tc.primary, tc.txnDate, tc.altDays, tc.overrideActive)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOutcomeMessage(t *testing.T) {
	t.Parallel()
	brc := runner.Result{Status: runner.StatusSuccess, Message: "Booked 07:30 [BRC] BK001", CourseID: "BRC"}
	plc := runner.Result{Status: runner.StatusSuccess, Message: "Booked 07:35 [PLC] BK002", CourseID: "PLC"}
	plcFail := runner.Result{Status: runner.StatusFailed, Message: "[PLC] no slot booked", CourseID: "PLC"}
	plcCancelled := runner.Result{Status: runner.StatusCancelled, Message: "[PLC] Run cancelled", CourseID: "PLC"}
	brcFail := runner.Result{Status: runner.StatusFailed, Message: "[BRC] no slot booked", CourseID: "BRC"}
	plcReserved := runner.Result{Status: runner.StatusFailed, Message: "[PLC] all tee times already reserved", CourseID: "PLC"}

	tests := []struct {
		name       string
		in         []runner.Result
		want       string
		wantBooked int
	}{
		{"no results -> sentinel", nil, "no slot booked", 0},
		{"single success verbatim", []runner.Result{brc}, "Booked 07:30 [BRC] BK001", 1},
		{"two successes sorted with cancel hint", []runner.Result{plc, brc},
			"2 bookings made — cancel any you don't want: Booked 07:30 [BRC] BK001; Booked 07:35 [PLC] BK002", 2},
		{"success + fail", []runner.Result{plcFail, brc}, "Booked 07:30 [BRC] BK001 (also: [PLC] no slot booked)", 1},
		{"success + cancelled", []runner.Result{brc, plcCancelled}, "Booked 07:30 [BRC] BK001 (also: [PLC] Run cancelled)", 1},
		{"failures sorted and joined", []runner.Result{plcReserved, brcFail},
			"[BRC] no slot booked; [PLC] all tee times already reserved", 0},
		{"empty failure messages dropped", []runner.Result{{CourseID: "BRC"}, plcFail}, "[PLC] no slot booked", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, booked := outcomeMessage(tc.in)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantBooked, booked)
		})
	}
}

func liveTexts(t *testing.T, batches []json.RawMessage) []string {
	t.Helper()
	var out []string
	for _, b := range batches {
		var steps []runner.Step
		if err := json.Unmarshal(b, &steps); err != nil {
			t.Fatal(err)
		}
		for _, s := range steps {
			out = append(out, s.Text)
		}
	}
	return out
}

func TestLiveLog_FlushesAllStepsInOrderOnClose(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	svc := preset.NewMockService(ctrl)
	var batches []json.RawMessage
	svc.EXPECT().AppendLiveSteps("u", gomock.Any()).DoAndReturn(func(_ string, b json.RawMessage) error {
		batches = append(batches, b)
		return nil
	}).AnyTimes()

	l := startLiveLog(svc, "u", time.Hour) // no ticks: everything lands on close
	for _, s := range []string{"a", "b", "c"} {
		l.add(runner.Step{Text: s})
	}
	l.close()
	assert.Equal(t, []string{"a", "b", "c"}, liveTexts(t, batches))
}

func TestLiveLog_OverCapKeepsTheOutcome(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	svc := preset.NewMockService(ctrl)
	var batches []json.RawMessage
	svc.EXPECT().AppendLiveSteps("u", gomock.Any()).DoAndReturn(func(_ string, b json.RawMessage) error {
		batches = append(batches, b)
		return nil
	}).AnyTimes()

	l := startLiveLog(svc, "u", time.Millisecond)
	for i := 0; i < liveLogMax+20; i++ {
		l.add(runner.Step{Text: fmt.Sprintf("s%d", i)})
		for len(l.ch) > 0 { // let the writer drain; add drops when the buffer is full
			runtime.Gosched()
		}
	}
	l.add(runner.Step{Text: "Done: booked."})
	l.close()

	texts := liveTexts(t, batches)
	assert.Equal(t, "Done: booked.", texts[len(texts)-1])
	assert.Contains(t, texts, "… 16 steps not shown here; see History")
	assert.LessOrEqual(t, len(texts), liveLogMax+6)
}

func TestLiveLog_AddNeverBlocks(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	svc := preset.NewMockService(ctrl)
	release := make(chan struct{})
	svc.EXPECT().AppendLiveSteps("u", gomock.Any()).DoAndReturn(func(string, json.RawMessage) error {
		<-release // a stuck database
		return nil
	}).AnyTimes()

	l := startLiveLog(svc, "u", time.Millisecond)
	start := time.Now()
	for i := 0; i < 2000; i++ {
		l.add(runner.Step{Text: "x"})
	}
	assert.Less(t, time.Since(start), 100*time.Millisecond, "add must not wait for the database")
	close(release)
	l.close()
}

// Regression for the 2026-11-28 run: two presets for one club account, differing
// only in username case, ran together and invalidated each other's session.
func TestDedupeClubAccounts_KeepsNewestPerCaseInsensitiveUser(t *testing.T) {
	t.Parallel()
	now := time.Now()
	presets := []preset.Preset{
		{UserName: "M1-0", UpdatedAt: now},
		{UserName: "m1-0", UpdatedAt: now.Add(-time.Hour)},
		{UserName: "other", UpdatedAt: now.Add(-time.Hour)},
	}
	keep, dupes := dedupeClubAccounts(presets)
	assert.Equal(t, []string{"M1-0", "other"}, userNames(keep))
	assert.Equal(t, []string{"m1-0"}, userNames(dupes))
}

func TestDedupeClubAccounts_NoDupes(t *testing.T) {
	t.Parallel()
	keep, dupes := dedupeClubAccounts([]preset.Preset{{UserName: "a"}, {UserName: "b"}})
	assert.Equal(t, []string{"a", "b"}, userNames(keep))
	assert.Empty(t, dupes)
}

func userNames(ps []preset.Preset) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.UserName)
	}
	return out
}

// processPreset end to end with the dry-run club: a cancel from the app must end
// the run as "cancelled" (not "failed") and clear the cancel flag.
func TestProcessPreset_UserCancelEndsCancelled(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	const key = "0000000000000000000000000000000000000000000000000000000000000000"
	enc, err := crypto.Encrypt("pw", key)
	assert.NoError(t, err)

	presets := preset.NewMockService(ctrl)
	creds := credentials.NewMockService(ctrl)
	hist := history.NewMockService(ctrl)

	presets.EXPECT().ConsumeSkipNextRun("u").Return(false, nil)
	presets.EXPECT().ResetLiveSteps("u").Return(nil)
	presets.EXPECT().AppendLiveSteps("u", gomock.Any()).Return(nil).AnyTimes()
	presets.EXPECT().GetPreset("u").Return(&preset.Preset{CancelRequested: true}, nil).AnyTimes()
	gomock.InOrder(
		presets.EXPECT().UpdatePresetRunStatus("u", preset.RunStatusRunning, "").Return(nil),
		presets.EXPECT().UpdatePresetRunStatus("u", preset.RunStatusCancelled, gomock.Any()).Return(nil),
	)
	presets.EXPECT().ClearCancelRequested("u").Return(nil)
	creds.EXPECT().Get("u").Return(&credentials.Credential{UserName: "u", PasswordEnc: enc}, nil)
	hist.EXPECT().LogAttempt(gomock.Any()).Return(nil)

	d := &deps.Dependencies{
		Config: &deps.Config{
			EncryptionKey:               key,
			SchedulerTxnDate:            wednesdayTxnDate,
			SchedulerCancelPollInterval: 10 * time.Millisecond,
		},
		Preset:      presets,
		Credentials: creds,
		History:     hist,
		Booker:      booker.NewDryRunClient(booker.DryRunScenarioTimeout),
		Notify:      notify.NewMockService(ctrl), // no topic set: never called
	}
	p := preset.Preset{UserName: "u", Cutoff: "8:15", RetryInterval: "1s", Timeout: "10m"}

	start := time.Now()
	err = processPreset(d, p)
	assert.ErrorIs(t, err, errRunCancelled)
	assert.Less(t, time.Since(start), 5*time.Second, "cancel must stop the run promptly")
}

// Regression: BRC and PLC both hit CODE103 on the same token. Only one may log
// in; the other must reuse the new token, or each login logs the other out.
func TestSharedRefresh_OneLoginPerStaleToken(t *testing.T) {
	t.Parallel()
	logins := 0
	refresh := sharedRefresh("t0", func() (string, error) {
		logins++
		return fmt.Sprintf("t%d", logins), nil
	})
	ctx := context.Background()
	a, err := refresh(ctx, "t0")
	assert.NoError(t, err)
	b, err := refresh(ctx, "t0") // second worker, same stale token
	assert.NoError(t, err)
	assert.Equal(t, "t1", a)
	assert.Equal(t, "t1", b)
	assert.Equal(t, 1, logins)

	c, _ := refresh(ctx, "t1") // the new token expires later: log in again
	assert.Equal(t, "t2", c)
	assert.Equal(t, 2, logins)
}

// Courses run one after another: the alt course is only tried after the
// primary books nothing, and is never touched once the primary books.
func TestProcessPreset_TriesCoursesOneAfterAnother(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		plcFree    bool
		wantOrder  []string
		wantLogged int
	}{
		{"primary books: alt never tried", true, []string{"slots PLC", "check PLC", "book PLC"}, 1},
		{"primary taken: alt tried after", false, []string{"slots PLC", "check PLC", "slots BRC", "check BRC", "book BRC"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			const key = "0000000000000000000000000000000000000000000000000000000000000000"
			enc, err := crypto.Encrypt("pw", key)
			assert.NoError(t, err)

			presets := preset.NewMockService(ctrl)
			presets.EXPECT().ConsumeSkipNextRun("u").Return(false, nil)
			presets.EXPECT().ResetLiveSteps("u").Return(nil)
			presets.EXPECT().AppendLiveSteps("u", gomock.Any()).Return(nil).AnyTimes()
			presets.EXPECT().GetPreset("u").Return(&preset.Preset{}, nil).AnyTimes()
			presets.EXPECT().UpdatePresetRunStatus("u", preset.RunStatusRunning, "").Return(nil)
			presets.EXPECT().UpdatePresetRunStatus("u", preset.RunStatusSuccess, gomock.Any()).Return(nil)
			presets.EXPECT().ClearCancelRequested("u").Return(nil)
			creds := credentials.NewMockService(ctrl)
			creds.EXPECT().Get("u").Return(&credentials.Credential{UserName: "u", PasswordEnc: enc}, nil)
			hist := history.NewMockService(ctrl)
			hist.EXPECT().LogAttempt(gomock.Any()).Return(nil).Times(tc.wantLogged)

			var order []string
			club := booker.NewMockClientInterface(ctrl)
			club.EXPECT().Login("u", "pw").Return("tok", nil)
			club.EXPECT().GetTeeTimeSlots("tok", gomock.Any(), wednesdayTxnDate).AnyTimes().DoAndReturn(
				func(_, course, _ string) ([]booker.TeeTimeSlot, error) {
					order = append(order, "slots "+course)
					return []booker.TeeTimeSlot{{CourseID: course, TeeTime: "1899-12-30T07:37:00", Session: "Morning", TeeBox: booker.StringOrNumber("1")}}, nil
				})
			club.EXPECT().CheckTeeTimeStatus("tok", gomock.Any()).AnyTimes().DoAndReturn(
				func(_ string, in booker.GolfCheckTeeTimeStatusInput) (*booker.CheckTeeTimeStatusResponse, error) {
					order = append(order, "check "+in.CourseID)
					if in.CourseID == "PLC" && !tc.plcFree {
						return &booker.CheckTeeTimeStatusResponse{Reason: "The flight has already been reserved"}, nil
					}
					return &booker.CheckTeeTimeStatusResponse{Status: true}, nil
				})
			club.EXPECT().BookTeeTime("tok", gomock.Any(), false).AnyTimes().DoAndReturn(
				func(_ string, in booker.GolfNewBooking2Input, _ bool) (*booker.BookingResponse, error) {
					order = append(order, "book "+in.CourseID)
					return &booker.BookingResponse{Status: true, Result: []booker.BookingResultItem{{Status: true, BookingID: "B1"}}}, nil
				})

			d := &deps.Dependencies{
				Config:      &deps.Config{EncryptionKey: key, SchedulerTxnDate: wednesdayTxnDate, SchedulerCancelPollInterval: time.Hour},
				Preset:      presets,
				Credentials: creds,
				History:     hist,
				Booker:      club,
				Notify:      notify.NewMockService(ctrl), // no topic set: never called
			}
			// Wednesday is a PLC day; WED opts in to BRC as the alt course.
			p := preset.Preset{UserName: "u", Cutoff: "8:15", RetryInterval: "1s", Timeout: "10m",
				AltCourseDays: sql.NullString{String: "WED", Valid: true}}

			assert.NoError(t, processPreset(d, p))
			assert.Equal(t, tc.wantOrder, order)
		})
	}
}
