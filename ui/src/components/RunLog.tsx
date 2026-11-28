'use client';

import { useEffect, useRef, useState } from 'react';
import { formatTimeSecMY } from '@/utils/date';

export interface RunStep {
  at: string;
  text: string;
  course?: string;
  /** Set by the scheduler on outcome lines; progress lines leave it empty. */
  kind?: 'ok' | 'fail';
}

/** "0:07" since the first step: the run lasts seconds, so offsets read faster than clock times. */
function offset(at: string, start: string): string {
  const s = Math.max(0, Math.round((new Date(at).getTime() - new Date(start).getTime()) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

function KindIcon({ kind }: { kind: 'ok' | 'fail' }) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      {kind === 'ok' ? <path d="M3.5 8.5l3 3 6-7" /> : <path d="M4.5 4.5l7 7m0-7l-7 7" />}
    </svg>
  );
}

const KIND_TEXT = {
  ok: 'font-semibold text-green-800 dark:text-green-300',
  fail: 'text-red-700 dark:text-red-300',
};

function StepList({ steps, live }: { steps: RunStep[]; live?: boolean }) {
  const listRef = useRef<HTMLOListElement>(null);
  const [scrolled, setScrolled] = useState(false);
  const pinnedToBottom = useRef(true);
  // Tag lines with their course only when BRC and PLC ran together.
  const multiCourse = new Set(steps.map((s) => s.course).filter(Boolean)).size > 1;
  const start = steps[0]?.at;

  useEffect(() => {
    // Follow new steps unless the member scrolled up to read.
    if (live && listRef.current && pinnedToBottom.current) {
      listRef.current.scrollTop = listRef.current.scrollHeight;
    }
  }, [live, steps.length]);

  const onScroll = () => {
    const el = listRef.current;
    if (!el) return;
    pinnedToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    setScrolled(el.scrollTop > 0);
  };

  return (
    <ol
      ref={listRef}
      onScroll={live ? onScroll : undefined}
      aria-live={live ? 'polite' : undefined}
      aria-label={live ? 'Live run log' : undefined}
      className={`mt-2 space-y-1 ${live ? 'max-h-80 overflow-y-auto overscroll-contain' : ''} ${
        scrolled ? '[mask-image:linear-gradient(to_bottom,transparent,black_1.5rem)]' : ''
      }`}
    >
      {steps.length === 0 && <li className="opacity-75">Starting…</li>}
      {steps.map((s, i) => {
        // The course tag already names the course; don't repeat it at the start of the line.
        const text = multiCourse && s.course && s.text.startsWith(`${s.course} `) ? s.text.slice(s.course.length + 1) : s.text;
        return (
          <li key={i} className={`flex gap-2 ${s.kind ? KIND_TEXT[s.kind] : ''}`}>
            <time
              dateTime={s.at}
              title={formatTimeSecMY(s.at)}
              className="w-9 shrink-0 text-right text-xs font-normal leading-5 tabular-nums opacity-75"
            >
              {start ? offset(s.at, start) : ''}
            </time>
            {s.kind ? <KindIcon kind={s.kind} /> : <span aria-hidden="true" className="w-4 shrink-0" />}
            <span className="min-w-0 break-words">
              {multiCourse && s.course && (
                <span className="mr-1.5 rounded border border-current/30 px-1 text-xs font-medium">
                  {s.course}
                </span>
              )}
              {s.kind === 'fail' && <span className="sr-only">Failed: </span>}
              {text}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

/**
 * Step-by-step log of what the scheduler did. Collapsed unless `defaultOpen`;
 * `live` renders it expanded as a polite live region that follows the newest step.
 */
export default function RunLog({
  steps,
  live,
  defaultOpen,
}: {
  steps?: RunStep[] | null;
  live?: boolean;
  defaultOpen?: boolean;
}) {
  if (live) {
    return (
      <div className="text-sm text-gray-700 dark:text-gray-300">
        <StepList steps={steps ?? []} live />
      </div>
    );
  }
  if (!steps?.length) return null;
  return (
    <details open={defaultOpen} className="mt-2 text-sm">
      <summary className="inline-flex min-h-11 cursor-pointer items-center font-medium underline underline-offset-2">
        What happened ({steps.length} steps)
      </summary>
      <StepList steps={steps} />
    </details>
  );
}
