import type { NextRequest } from 'next/server';
import { addCalendarDaysYmd, formatWeekdayDateMY, isoToYmdMalaysia } from '@/utils/date';
import { NextResponse } from 'next/server';
import {
  MOCK_SESSION_COOKIE,
  mockAdminUsers,
  mockBookingResponse,
  mockHistoryResponse,
  mockPresetFull,
  mockSlotsResponse,
  mockUser,
} from '@/mocks/api-fixtures';

function json(data: unknown, init?: ResponseInit) {
  return NextResponse.json(data, init);
}

function mockRole(): 'ADMIN' | 'NON_ADMIN' {
  return process.env.NEXT_PUBLIC_MOCK_ROLE === 'ADMIN' ? 'ADMIN' : 'NON_ADMIN';
}

// Mutable in-memory mock so PUT /preset toggles (enable, override, etc.) survive
// across requests within a single `next dev` process and the homepage / settings
// reflect them immediately. Reset when the dev server restarts.
type MockPreset = ReturnType<typeof mockPresetFull>;
type PresetPatch = Partial<
  Pick<
    MockPreset,
    | 'enabled'
    | 'enable_notifications'
    | 'cutoff'
    | 'retry_interval'
    | 'timeout'
    | 'booking_open'
    | 'ntfy_topic'
    | 'course'
    | 'override_course'
    | 'override_until'
  >
>;
const presetState: MockPreset = mockPresetFull();
if (process.env.NEXT_PUBLIC_MOCK_PRESET_ENABLED === 'true') {
  presetState.enabled = true;
}

// NEXT_PUBLIC_MOCK_RUN=live: GET /preset replays a scripted dry run (BRC + PLC in parallel)
// on a 40s loop: steps appear over the first 18s, then it shows as finished until the loop restarts.
const SCRIPTED_RUN: { after: number; text: string; course?: string; kind?: 'ok' | 'fail' }[] = [
  { after: 0, text: 'Logged in to the club.' },
  { after: 0.4, text: 'Trying BRC and PLC at the same time.' },
  { after: 1.2, text: 'BRC on Sat 5 Dec: 3 tee times before your 8:15 AM cutoff.', course: 'BRC' },
  { after: 1.4, text: 'PLC on Sat 5 Dec: 2 tee times before your 8:15 AM cutoff.', course: 'PLC' },
  { after: 2.5, text: 'Booking window not open yet; waiting 5s.', course: 'BRC' },
  { after: 2.7, text: 'Booking window not open yet; waiting 5s.', course: 'PLC' },
  { after: 7.6, text: '7:30 AM tee 1: open.', course: 'BRC' },
  { after: 7.8, text: '7:37 AM tee 10: Reserved by another member.', course: 'PLC' },
  { after: 8.0, text: '7:30 AM tee 1: waiting 3s before booking (the club requires it).', course: 'BRC' },
  { after: 8.6, text: '7:45 AM tee 1: open.', course: 'PLC' },
  { after: 8.8, text: '7:45 AM tee 1: waiting 3s before booking (the club requires it).', course: 'PLC' },
  { after: 11.2, text: '7:30 AM tee 1: booking failed: Club rate limit hit.', course: 'BRC', kind: 'fail' },
  { after: 11.4, text: 'Club rate limit hit; waiting 3s before trying again.', course: 'BRC' },
  { after: 12.1, text: '7:45 AM tee 1: booked. Booking ID 884213.', course: 'PLC', kind: 'ok' },
  { after: 14.5, text: '7:30 AM tee 1: booked. Booking ID 884219.', course: 'BRC', kind: 'ok' },
];
const RUN_SECONDS = 18;
const LOOP_SECONDS = 40;
let firstRequestAt: number | null = null;

function simulatedRun(): MockPreset {
  firstRequestAt ??= Date.now();
  const loopMs = LOOP_SECONDS * 1000;
  const startedAt = Date.now() - ((Date.now() - firstRequestAt) % loopMs);
  const elapsed = (Date.now() - startedAt) / 1000;
  // Name the real booking day (7 days after the run) so the script matches the Home header.
  const day = formatWeekdayDateMY(addCalendarDaysYmd(isoToYmdMalaysia(new Date(startedAt).toISOString()), 7)).replace(',', '');
  const live_steps = SCRIPTED_RUN.filter((s) => s.after <= elapsed).map((s) => ({
    at: new Date(startedAt + s.after * 1000).toISOString(),
    text: s.text.replace('Sat 5 Dec', day),
    course: s.course,
    kind: s.kind,
  }));
  const done = elapsed >= RUN_SECONDS;
  return {
    ...presetState,
    enabled: true,
    live_steps,
    last_run_status: done ? 'success' : 'running',
    last_run_message: done ? `Booked BRC 7:30 AM and PLC 7:45 AM on ${day}.` : '',
    last_run_at: done ? new Date(startedAt + RUN_SECONDS * 1000).toISOString() : null,
  };
}

function mergePresetUpdate(body: PresetPatch) {
  if (typeof body.enabled === 'boolean') presetState.enabled = body.enabled;
  if (typeof body.enable_notifications === 'boolean') {
    presetState.enable_notifications = body.enable_notifications;
  }
  if (typeof body.cutoff === 'string') presetState.cutoff = body.cutoff;
  if (typeof body.retry_interval === 'string') presetState.retry_interval = body.retry_interval;
  if (typeof body.timeout === 'string') presetState.timeout = body.timeout;
  if (typeof body.booking_open === 'string') presetState.booking_open = body.booking_open;
  if (typeof body.ntfy_topic === 'string') presetState.ntfy_topic = body.ntfy_topic;
  if (typeof body.course === 'string') presetState.course = body.course;
  if (typeof body.override_course === 'string') presetState.override_course = body.override_course;
  if (body.override_until === null || typeof body.override_until === 'string') {
    presetState.override_until = body.override_until ?? null;
  }
}

function isLoggedIn(req: NextRequest) {
  return req.cookies.get(MOCK_SESSION_COOKIE)?.value === '1';
}

function segments(pathname: string) {
  return pathname
    .replace(/^\/api\/v1\/?/, '')
    .split('/')
    .filter(Boolean);
}

/** Handles `/api/v1/*` when NEXT_PUBLIC_USE_MOCK_API=true (local preview only). */
export async function handleDevMockRequest(req: NextRequest): Promise<Response> {
  const segs = segments(req.nextUrl.pathname);
  const method = req.method;

  if (segs[0] === 'auth' && segs[1] === 'me' && method === 'GET') {
    if (!isLoggedIn(req)) {
      return json({ message: 'Unauthorized' }, { status: 401 });
    }
    return json({ user: mockUser(mockRole()) });
  }

  if (segs[0] === 'auth' && segs[1] === 'login' && method === 'POST') {
    let body: { username?: string; password?: string } = {};
    try {
      body = (await req.json()) as { username?: string; password?: string };
    } catch {
      /* empty */
    }
    const username = typeof body.username === 'string' ? body.username : 'mockuser';
    const res = json({
      user: mockUser(mockRole(), username),
    });
    res.cookies.set(MOCK_SESSION_COOKIE, '1', {
      path: '/',
      sameSite: 'lax',
      maxAge: 60 * 60 * 24,
    });
    return res;
  }

  if (segs[0] === 'auth' && segs[1] === 'logout' && method === 'POST') {
    const res = json({});
    res.cookies.set(MOCK_SESSION_COOKIE, '', { path: '/', maxAge: 0 });
    return res;
  }

  if (!isLoggedIn(req)) {
    return json({ message: 'Unauthorized' }, { status: 401 });
  }

  if (segs[0] === 'preset' && segs.length === 1 && method === 'GET') {
    if (process.env.NEXT_PUBLIC_MOCK_RUN === 'live') return json(simulatedRun());
    return json(presetState);
  }

  if (segs[0] === 'preset' && segs.length === 1 && method === 'PUT') {
    let body: PresetPatch = {};
    try {
      body = (await req.json()) as PresetPatch;
    } catch {
      // Invalid JSON: fall through with empty patch (mock is permissive).
    }
    mergePresetUpdate(body);
    return json({});
  }

  if (segs[0] === 'preset' && segs[1] === 'cancel' && method === 'POST') {
    return json({});
  }

  if (segs[0] === 'preset' && segs[1] === 'skip-next') {
    if (method === 'POST') {
      if (!presetState.enabled) {
        return json({ message: 'auto-booker is not enabled for this account' }, { status: 409 });
      }
      presetState.skip_next_run = true;
      return json({ status: 'skip_requested' });
    }
    if (method === 'DELETE') {
      presetState.skip_next_run = false;
      return json({ status: 'skip_cleared' });
    }
    return json({ message: 'method not allowed' }, { status: 405 });
  }

  if (segs[0] === 'slots' && method === 'GET') {
    return json(mockSlotsResponse);
  }

  if (segs[0] === 'booking' && segs.length === 1 && method === 'GET') {
    return json(mockBookingResponse);
  }

  if (segs[0] === 'booking' && segs[1] === 'book' && method === 'POST') {
    return json({ bookingID: 'MOCK-NEW' });
  }

  if (segs[0] === 'booking' && segs[1] === 'cancel' && method === 'POST') {
    return json({});
  }

  if (segs[0] === 'booking' && segs[1] === 'check-status' && method === 'GET') {
    return json({ ok: true });
  }

  if (segs[0] === 'history' && method === 'GET') {
    return json(mockHistoryResponse);
  }

  if (segs[0] === 'admin' && segs[1] === 'users' && segs.length === 2 && method === 'GET') {
    return json(mockAdminUsers);
  }

  if (segs[0] === 'admin' && segs[1] === 'register' && method === 'POST') {
    return json({ ok: true });
  }

  if (segs[0] === 'admin' && segs[1] === 'users' && segs.length === 3 && method === 'DELETE') {
    return json({});
  }

  if (
    segs[0] === 'admin' &&
    segs[1] === 'users' &&
    segs.length === 4 &&
    segs[3] === 'role' &&
    method === 'PUT'
  ) {
    return json({});
  }

  if (segs[0] === 'admin' && segs[1] === 'presets' && segs.length === 3 && method === 'DELETE') {
    return json({});
  }

  return json(
    { message: `Dev mock: unhandled ${method} /api/v1/${segs.join('/')}` },
    { status: 501 },
  );
}
