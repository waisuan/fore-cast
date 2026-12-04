import { act, render, screen, waitFor } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { ToastProvider } from '@/contexts/ToastContext';
import HomeContent from './HomeContent';

vi.mock('@/utils/api', () => ({
  api: {
    get: vi.fn(),
    post: vi.fn(),
    delete: vi.fn(),
  },
  ApiError: class ApiError extends Error {
    name = 'ApiError';
    constructor(
      message: string,
      public status = 500,
    ) {
      super(message);
    }
  },
  API_ENDPOINTS: {
    preset: '/api/v1/preset',
    presetCancel: '/api/v1/preset/cancel',
    presetSkipNext: '/api/v1/preset/skip-next',
  },
}));

import { api } from '@/utils/api';

interface PresetPayload {
  enabled: boolean;
  last_run_status: string;
  last_run_message: string;
  last_run_at: string | null;
  override_course: string;
  override_until: string | null;
  skip_next_run: boolean;
  alt_course_days: string[];
  live_steps?: { at: string; text: string; course?: string; kind?: 'ok' | 'fail' }[];
}

function basePayload(over: Partial<PresetPayload> = {}): PresetPayload {
  return {
    enabled: true,
    last_run_status: 'idle',
    last_run_message: '',
    last_run_at: null,
    override_course: '',
    override_until: null,
    skip_next_run: false,
    alt_course_days: [],
    ...over,
  };
}

function renderHome() {
  return render(
    <ToastProvider>
      <HomeContent />
    </ToastProvider>,
  );
}

describe('HomeContent upcoming banner — alt course sub-line', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // Pin "now" to 2026-05-09 12:00 UTC = 2026-05-09 20:00 MY (Saturday,
    // before 21:55 fire). Next fire YMD = 2026-05-09 (Sat), booking YMD =
    // 2026-05-16 (Sat). Backend course for Sat = PLC, so alt course = BRC.
    // Only fake `Date` so React Testing Library's `waitFor` polling (which
    // uses real setTimeout/setInterval) still drives the async assertions.
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-05-09T12:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows "If nothing is booked, tries <alt> next." when the booking weekday is opted in', async () => {
    vi.mocked(api.get).mockResolvedValue(basePayload({ alt_course_days: ['SAT'] }));

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    const alt = screen.getByText(/If nothing is booked, tries/i);
    expect(alt).toBeInTheDocument();
    expect(alt.textContent).toMatch(/BRC/);
  });

  it('omits the alt sub-line when the booking weekday is not opted in', async () => {
    vi.mocked(api.get).mockResolvedValue(basePayload({ alt_course_days: ['MON', 'WED'] }));

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('omits the alt sub-line when an override is active for the next fire', async () => {
    // Override BRC pinned through next year — applies to the next fire, so the
    // alt path must be suppressed even though SAT is opted in.
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        alt_course_days: ['SAT'],
        override_course: 'BRC',
        override_until: '2030-01-01T00:00:00Z',
      }),
    );

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    expect(screen.getByText(/\(override\)/i)).toBeInTheDocument();
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('omits the alt sub-line when alt_course_days is empty', async () => {
    vi.mocked(api.get).mockResolvedValue(basePayload({ alt_course_days: [] }));

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('also shows the alt sub-line in the skipped variant', async () => {
    // skip_next_run shifts the fire date by +1 day -> 2026-05-10 (Sun),
    // booking YMD = 2026-05-17 (Sun). Backend course for Sun = BRC, alt = PLC.
    vi.mocked(api.get).mockResolvedValue(
      basePayload({ skip_next_run: true, alt_course_days: ['SUN'] }),
    );

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/upcoming auto-booking run is/i)).toBeInTheDocument();
    });
    const alt = screen.getByText(/If nothing is booked, tries/i);
    expect(alt).toBeInTheDocument();
    expect(alt.textContent).toMatch(/PLC/);
  });

  it('hides the upcoming card entirely while the scheduler is running', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({ last_run_status: 'running', alt_course_days: ['SAT'] }),
    );

    renderHome();

    // The running banner replaces the upcoming card; wait for its cancel
    // button to ensure load() has settled before checking absence.
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /cancel run/i })).toBeInTheDocument();
    });
    expect(screen.queryByText(/Next auto-booking:/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('hides the upcoming card when auto-booker is disabled', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({ enabled: false, alt_course_days: ['SAT'] }),
    );

    renderHome();

    // The static "View slots & book" nav link is always rendered; wait on it
    // to confirm the initial load() resolved.
    await waitFor(() => {
      expect(screen.getByRole('link', { name: /view slots/i })).toBeInTheDocument();
    });
    expect(screen.queryByText(/Next auto-booking:/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('coerces a null alt_course_days payload to no alt sub-line', async () => {
    // Backend may return null when the SQL column is invalid; the
    // Array.isArray hydration guard should map that to an empty array.
    vi.mocked(api.get).mockResolvedValue(
      basePayload({ alt_course_days: null as unknown as string[] }),
    );

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    expect(screen.queryByText(/If nothing is booked, tries/i)).not.toBeInTheDocument();
  });

  it('shows the alt sub-line when an expired override leaves override_course set', async () => {
    // override_until in the past => override is not active for the next fire,
    // so the alt path should re-engage even though override_course is set.
    // (Backend would normally clear this on GET, but the predicate's timed
    // branch is exercised independently here.)
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        alt_course_days: ['SAT'],
        override_course: 'BRC',
        override_until: '2020-01-01T00:00:00Z',
      }),
    );

    renderHome();

    await waitFor(() => {
      expect(screen.getByText(/Next auto-booking:/i)).toBeInTheDocument();
    });
    expect(screen.queryByText(/\(override\)/i)).not.toBeInTheDocument();
    const alt = screen.getByText(/If nothing is booked, tries/i);
    expect(alt.textContent).toMatch(/BRC/);
  });
});

describe('HomeContent last run and off state', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('always shows the last run result with a link to its run log, even days later', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        last_run_status: 'failed',
        last_run_message: '[PLC] no slot booked — last club reply: This Flight Is Blocked',
        last_run_at: '2026-01-01T14:00:03Z',
      }),
    );
    renderHome();

    expect(await screen.findByRole('heading', { name: 'Last run booked nothing' })).toBeInTheDocument();
    expect(screen.getByText(/last club reply: This Flight Is Blocked/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'All runs in History' })).toHaveAttribute('href', '/history');
  });

  it('prompts to set up auto-booking when it is off', async () => {
    vi.mocked(api.get).mockResolvedValue(basePayload({ enabled: false }));
    renderHome();

    expect(await screen.findByText('Auto-booking is off.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Set up auto-booking' })).toHaveAttribute('href', '/settings');
  });

  it('shows the live run log while a run is in progress', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        last_run_status: 'running',
        live_steps: [
          { at: '2026-11-28T14:00:01Z', text: 'Logged in to the club.' },
          { at: '2026-11-28T14:00:02Z', text: '7:37 AM tee 1: open.', course: 'PLC' },
          { at: '2026-11-28T14:00:02Z', text: '7:37 AM tee 1: This Flight Is Blocked', course: 'BRC' },
        ],
      }),
    );
    renderHome();

    const log = await screen.findByRole('list', { name: 'Live run log' });
    expect(log).toHaveAttribute('aria-live', 'polite');
    expect(screen.getByText('7:37 AM tee 1: open.')).toBeInTheDocument();
    // Two courses ran together, so each line carries its course tag.
    expect(screen.getByText('BRC')).toBeInTheDocument();
  });

  it('says Starting… before the first live step arrives', async () => {
    vi.mocked(api.get).mockResolvedValue(basePayload({ last_run_status: 'running', live_steps: [] }));
    renderHome();
    expect(await screen.findByText('Starting…')).toBeInTheDocument();
  });

  it('keeps the finished run log on the last-run card, collapsed', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        last_run_status: 'success',
        last_run_message: 'Booked 7:37 AM',
        last_run_at: '2026-11-28T14:00:05Z',
        live_steps: [
          { at: '2026-11-28T14:00:01Z', text: 'Logged in to the club.' },
          { at: '2026-11-28T14:00:05Z', text: 'Done: booked.', course: 'PLC' },
        ],
      }),
    );
    renderHome();

    expect(await screen.findByText('What happened (2 steps)')).toBeInTheDocument();
    expect(screen.getByText('Done: booked.').closest('details')).not.toHaveAttribute('open');
  });

  it('heads the live card with the booking day and courses, without repeating the course per line', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        last_run_status: 'running',
        live_steps: [
          { at: '2026-11-28T14:00:01Z', text: 'Logged in to the club.' },
          { at: '2026-11-28T14:00:02Z', text: 'PLC on Sat 5 Dec: 2 tee times before your 8:15 AM cutoff.', course: 'PLC' },
          { at: '2026-11-28T14:00:02Z', text: 'BRC on Sat 5 Dec: 3 tee times before your 8:15 AM cutoff.', course: 'BRC' },
        ],
      }),
    );
    renderHome();

    expect(await screen.findByRole('heading', { name: /Booking .*5 Dec.* on PLC, then BRC/ })).toBeInTheDocument();
    expect(screen.getAllByText('on Sat 5 Dec: 2 tee times before your 8:15 AM cutoff.', { exact: false })).toHaveLength(1);
    expect(screen.queryByText(/^PLC on Sat/)).not.toBeInTheDocument();
  });

  it('marks booked and failed lines so the outcome stands out', async () => {
    vi.mocked(api.get).mockResolvedValue(
      basePayload({
        last_run_status: 'running',
        live_steps: [
          { at: '2026-11-28T14:00:01Z', text: '7:30 AM tee 1: booking failed: rate limit', course: 'PLC', kind: 'fail' },
          { at: '2026-11-28T14:00:04Z', text: '7:30 AM tee 1: booked. Booking ID 1.', course: 'PLC', kind: 'ok' },
        ],
      }),
    );
    renderHome();

    expect(await screen.findByText('Failed:')).toHaveClass('sr-only');
    expect(screen.getByText('7:30 AM tee 1: booked. Booking ID 1.').closest('li')).toHaveClass('font-semibold');
  });

  it('keeps the run on screen when a background poll fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      vi.mocked(api.get)
        .mockResolvedValueOnce(
          basePayload({ last_run_status: 'running', live_steps: [{ at: '2026-11-28T14:00:01Z', text: 'Logged in to the club.' }] }),
        )
        .mockRejectedValue(new Error('network'));
      renderHome();
      expect(await screen.findByText('Logged in to the club.')).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(2100);
      });
      expect(screen.getByText('Reconnecting…')).toBeInTheDocument();
      expect(screen.getByText('Logged in to the club.')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Cancel run' })).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('announces the result when a watched run finishes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      vi.mocked(api.get)
        .mockResolvedValueOnce(basePayload({ last_run_status: 'running', live_steps: [] }))
        .mockResolvedValue(
          basePayload({
            last_run_status: 'failed',
            last_run_message: 'No tee times left.',
            last_run_at: '2026-11-28T14:00:20Z',
            live_steps: [{ at: '2026-11-28T14:00:20Z', text: 'Done: nothing booked.', kind: 'fail' }],
          }),
        );
      renderHome();
      expect(await screen.findByText('Starting…')).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(2100);
      });
      expect(screen.getAllByRole('status').some((el) => el.textContent === 'Last run booked nothing. No tee times left.')).toBe(true);
      // A run that booked nothing opens its log.
      expect(screen.getByText('Done: nothing booked.').closest('details')).toHaveAttribute('open');
    } finally {
      vi.useRealTimers();
    }
  });
});
