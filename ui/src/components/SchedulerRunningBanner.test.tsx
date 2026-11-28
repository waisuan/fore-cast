import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import SchedulerRunningBanner from './SchedulerRunningBanner';

describe('SchedulerRunningBanner', () => {
  it('asks once before cancelling, then calls onCancel', () => {
    const onCancel = vi.fn();
    render(<SchedulerRunningBanner cancelLoading={false} onCancel={onCancel} />);

    fireEvent.click(screen.getByRole('button', { name: 'Cancel run' }));
    expect(onCancel).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Keep running' })).toHaveFocus();

    fireEvent.click(screen.getByRole('button', { name: 'Yes, stop it' }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it('Keep running and Escape back out without cancelling', () => {
    const onCancel = vi.fn();
    render(<SchedulerRunningBanner cancelLoading={false} onCancel={onCancel} />);

    fireEvent.click(screen.getByRole('button', { name: 'Cancel run' }));
    fireEvent.click(screen.getByRole('button', { name: 'Keep running' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel run' }));
    fireEvent.keyDown(screen.getByRole('group', { name: 'Confirm cancel' }), { key: 'Escape' });

    expect(screen.getByRole('button', { name: 'Cancel run' })).toBeInTheDocument();
    expect(onCancel).not.toHaveBeenCalled();
  });

  it('shows Stopping… while the cancel is in flight', () => {
    render(<SchedulerRunningBanner cancelLoading onCancel={vi.fn()} />);
    expect(screen.getByText('Stopping…')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Cancel run' })).not.toBeInTheDocument();
  });
});
