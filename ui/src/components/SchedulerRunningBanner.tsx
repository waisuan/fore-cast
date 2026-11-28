'use client';

import { useEffect, useRef, useState } from 'react';
import Spinner from './Spinner';

export type SchedulerRunningBannerProps = {
  cancelLoading: boolean;
  onCancel: () => void;
};

/**
 * "Cancel run" as a quiet text button that asks once before stopping: a mid-race
 * cancel is rarely wanted and easy to hit by accident on a phone.
 */
export function CancelRunControl({ cancelLoading, onCancel }: SchedulerRunningBannerProps) {
  const [confirming, setConfirming] = useState(false);
  const keepRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (confirming) keepRef.current?.focus();
  }, [confirming]);

  if (cancelLoading) {
    return (
      <span className="inline-flex min-h-11 items-center gap-2 text-sm" aria-live="polite">
        <Spinner className="h-4 w-4" /> Stopping…
      </span>
    );
  }
  if (!confirming) {
    return (
      <button
        type="button"
        onClick={() => setConfirming(true)}
        className="inline-flex min-h-11 shrink-0 items-center text-sm font-medium underline underline-offset-2 hover:no-underline"
      >
        Cancel run
      </button>
    );
  }
  return (
    <div
      role="group"
      aria-label="Confirm cancel"
      onKeyDown={(e) => e.key === 'Escape' && setConfirming(false)}
      className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm"
    >
      <span className="font-medium">Stop this run?</span>
      <button
        type="button"
        onClick={() => {
          // The run stays "running" until the scheduler sees the cancel; don't ask again meanwhile.
          setConfirming(false);
          onCancel();
        }}
        className="inline-flex min-h-11 items-center rounded px-3 font-medium text-red-700 underline underline-offset-2 hover:bg-red-50 dark:text-red-300 dark:hover:bg-red-950/40"
      >
        Yes, stop it
      </button>
      <button
        ref={keepRef}
        type="button"
        onClick={() => setConfirming(false)}
        className="inline-flex min-h-11 items-center rounded px-3 font-medium underline underline-offset-2 hover:no-underline"
      >
        Keep running
      </button>
    </div>
  );
}

export default function SchedulerRunningBanner({ cancelLoading, onCancel }: SchedulerRunningBannerProps) {
  return (
    <div className="flex flex-col gap-1 rounded-lg border border-blue-200 bg-blue-50 px-4 py-3 text-sm text-blue-800 sm:flex-row sm:items-center sm:justify-between sm:gap-3 dark:border-blue-800 dark:bg-blue-900/30 dark:text-blue-300">
      <p>
        <strong className="font-semibold">Auto-booking is running now.</strong> Manual booking is paused
        until it finishes; the result and a step-by-step log appear on Home and in History.
      </p>
      <CancelRunControl cancelLoading={cancelLoading} onCancel={onCancel} />
    </div>
  );
}
