import type { Page } from '@playwright/test';
import { execFile } from 'node:child_process';

import { expect, expectAccessible, settle, shot, test, toasts } from './fixtures';

// Settings → Jobs (ADR 0050, section 6; docs/background.md): the reference
// app queues a reminder for tomorrow and one that fails, and starts a hold
// that waits (app/content/background.go); a worker runs what is due on
// their own queue, so the failed one is kept. The administrator sees the
// three tabs, cancels a queued job and a process after a question, and
// retries the failed job, from the keyboard where a person would.

test.describe.configure({ mode: 'serial' });

// command runs the server's binary on its database (global-setup.ts).
function command(...args: string[]): Promise<void> {
    const cmd = JSON.parse(process.env.PANNIER_E2E_COMMAND ?? '{}') as {
        binary: string;
        cwd: string;
        env: NodeJS.ProcessEnv;
    };
    return new Promise((resolve, reject) => {
        execFile(cmd.binary, args, { cwd: cmd.cwd, env: cmd.env }, (err) => (err ? reject(err) : resolve()));
    });
}

test.beforeAll(async () => {
    await command('reference:sample-jobs');
    await command('queue:work', '--queue=reference', '--stop-when-empty');
});

// shots saves the page light and dark, wide and at 390 px, when
// PANNIER_E2E_SHOTS is set.
async function shots(page: Page, name: string) {
    if (!process.env.PANNIER_E2E_SHOTS) {
        return;
    }
    for (const scheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme: scheme });
        await page.setViewportSize({ width: 1280, height: 800 });
        // Let the colours' transitions finish.
        await page.waitForTimeout(400);
        await shot(page, `${name}-${scheme}`);
        await page.setViewportSize({ width: 390, height: 844 });
        await shot(page, `${name}-${scheme}-phone`);
    }
    await page.emulateMedia({ colorScheme: 'light' });
    await page.setViewportSize({ width: 1280, height: 800 });
}

test('queued, failed and processes, with Cancel and Retry', async ({ page }) => {
    // Under Settings, beside System.
    await page.goto('/admin/');
    await settle(page);
    await page.getByRole('link', { name: 'Settings', exact: true }).click();
    await settle(page);
    await page.getByRole('link', { name: 'Jobs', exact: true }).first().click();
    await page.waitForURL(/\/admin\/jobs$/);
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Jobs', level: 1 })).toBeVisible();

    // Queued: the reminder waits for tomorrow; the hold's next step is the
    // process's, with no Cancel of its own, and says why in its dialog.
    const reminder = page.getByRole('row').filter({ hasText: 'content.ReminderEmail' }).first();
    await expect(reminder).toContainText('Waits until');
    const step = page.getByRole('row').filter({ hasText: 'Next step of a process' }).first();
    await expect(step).toBeVisible();
    await expect(step.getByRole('button', { name: /^Cancel/ })).toHaveCount(0);
    await step.getByRole('rowheader').getByRole('button').click();
    const stepDetails = page.getByRole('dialog', { name: 'Queued job' });
    await expect(stepDetails).toContainText('Cancel the process instead');
    await expectAccessible(page, 'a queued job');
    await stepDetails.getByRole('button', { name: 'Close' }).click();
    // Never what a job carries.
    await expect(page.getByText('reservation_id')).toHaveCount(0);
    await expectAccessible(page, 'the Jobs tool, Queued');
    await shots(page, 'jobs-queued');

    // Cancel asks first; keeping the job changes nothing.
    // Named with the end of its ID, which tells two reminders apart.
    const cancel = reminder.getByRole('button', { name: /^Cancel content\.ReminderEmail [0-9a-f]{8}$/ });
    await cancel.focus();
    await page.keyboard.press('Enter');
    const ask = page.getByRole('dialog', { name: 'Cancel this job?' });
    await expect(ask).toBeVisible();
    await expect(ask).toContainText('on the queue reference');
    // Focus moves into the question.
    await expect(ask.locator(':focus')).toHaveCount(1);
    await expectAccessible(page, 'asking before cancelling a job');
    await ask.getByRole('button', { name: 'Keep job' }).click();
    await expect(ask).toBeHidden();
    await expect(reminder).toBeVisible();
    const before = await page.getByRole('row').filter({ hasText: 'content.ReminderEmail' }).count();
    await cancel.click();
    await page.getByRole('dialog', { name: 'Cancel this job?' }).getByRole('button', { name: 'Cancel job' }).click();
    await expect(toasts(page).getByText('content.ReminderEmail was cancelled and will not run.')).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'content.ReminderEmail' })).toHaveCount(before - 1);

    // Failed: the reminder that failed, with the kind of error and a
    // reference, never the error's text; Retry from the keyboard puts it
    // back on its queue.
    await page.getByRole('link', { name: /^Failed/ }).click();
    await page.waitForURL(/tab=failed/);
    await settle(page);
    const failed = page.getByRole('row').filter({ hasText: 'content.ReminderEmail' }).first();
    await expect(failed).toContainText('The job returned an error.');
    await expect(failed).not.toContainText('the mail server refused the connection');
    await expectAccessible(page, 'the Jobs tool, Failed');
    await shots(page, 'jobs-failed');
    await failed.getByRole('rowheader').getByRole('button').click();
    const details = page.getByRole('dialog', { name: 'Failed job' });
    await expect(details).toContainText('The server log has the whole message');
    await expect(details).not.toContainText('421 4.7.0');
    await expectAccessible(page, 'a failed job');
    await details.getByRole('button', { name: 'Close' }).click();
    const failedBefore = await page.getByRole('row').filter({ hasText: 'content.ReminderEmail' }).count();
    const retry = failed.getByRole('button', { name: /^Retry content\.ReminderEmail [0-9a-f]{8}$/ });
    await retry.focus();
    await page.keyboard.press('Enter');
    await expect(toasts(page).getByText('content.ReminderEmail is back on its queue.')).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'content.ReminderEmail' })).toHaveCount(failedBefore - 1);

    // Processes: the hold waits; Cancel asks, and the run ends cancelled.
    await page.getByRole('link', { name: 'Processes' }).click();
    await page.waitForURL(/tab=processes/);
    await settle(page);
    const hold = page
        .getByRole('row')
        .filter({ hasText: 'content.HoldReservation' })
        .filter({ hasText: 'Waiting' })
        .first();
    await expect(hold).toBeVisible();
    await expectAccessible(page, 'the Jobs tool, Processes');
    await shots(page, 'jobs-processes');
    // Named with the end of its ID and when it started, which tell two
    // holds apart, in the button and the question.
    await hold.getByRole('button', { name: /^Cancel content\.HoldReservation [0-9a-f]{8}, started / }).click();
    const stop = page.getByRole('dialog', { name: 'Cancel this process?' });
    await expect(stop).toContainText('no step starts after it');
    await expect(stop).toContainText(/content\.HoldReservation \([0-9a-f]{8}, started /);
    await stop.getByRole('button', { name: 'Cancel process' }).click();
    await expect(toasts(page).getByText(/content\.HoldReservation was cancelled/)).toBeVisible();
    await page.getByLabel('Show').selectOption('cancelled');
    await expect(page.getByRole('row').filter({ hasText: 'content.HoldReservation' }).first()).toContainText(
        'Cancelled',
    );
});

// A retry Pannier cannot confirm: a failed job of the sync connection whose
// job fails again when it runs. The page says to check it, offers Dismiss
// only, and Dismiss asks first.
test('a retry that did not confirm is dismissed, never retried again', async ({ page }) => {
    await command('reference:sync-failure');
    await page.goto('/admin/jobs?tab=failed');
    await settle(page);
    const row = () => page.getByRole('row').filter({ hasText: 'reference-sync on sync' });
    await expect(row()).toHaveCount(1);
    await row()
        .getByRole('button', { name: /^Retry content\.ReminderEmail [0-9a-f]{8}$/ })
        .click();
    await expect(
        toasts(page).getByText(
            /^Retrying content\.ReminderEmail finished with an error, so it may have run or been queued again\./,
        ),
    ).toBeVisible();
    await expect(row()).toContainText('Retry not confirmed');
    await expect(row().getByRole('button', { name: /^Retry/ })).toHaveCount(0);
    const dismiss = row().getByRole('button', { name: /^Dismiss content\.ReminderEmail [0-9a-f]{8}$/ });
    await expect(dismiss).toBeVisible();
    await expectAccessible(page, 'the Jobs tool, a retry not confirmed');
    await shots(page, 'jobs-uncertain');
    await row().getByRole('rowheader').getByRole('button').click();
    const details = page.getByRole('dialog', { name: 'Failed job' });
    await expect(details).toContainText('may have run or been queued again; check before acting');
    await expect(details.getByRole('button', { name: 'Retry' })).toHaveCount(0);
    await expectAccessible(page, 'a failed job whose retry did not confirm');
    await details.getByRole('button', { name: 'Close' }).click();

    // Dismiss asks; keeping the job changes nothing.
    await dismiss.focus();
    await page.keyboard.press('Enter');
    const ask = page.getByRole('dialog', { name: 'Dismiss this failed job?' });
    await expect(ask).toContainText('checked whether its retry ran it or queued it again');
    await expect(ask.locator(':focus')).toHaveCount(1);
    await expectAccessible(page, 'asking before dismissing a failed job');
    await ask.getByRole('button', { name: 'Keep job' }).click();
    await expect(ask).toBeHidden();
    await expect(row()).toHaveCount(1);
    await dismiss.click();
    await page
        .getByRole('dialog', { name: 'Dismiss this failed job?' })
        .getByRole('button', { name: 'Dismiss job' })
        .click();
    await expect(
        toasts(page).getByText('content.ReminderEmail was dismissed from the list of failed jobs.'),
    ).toBeVisible();
    await expect(row()).toHaveCount(0);
});

test('the narrow layout keeps the table in its card', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/admin/jobs?tab=failed');
    await settle(page);
    await expect(page.getByRole('heading', { name: 'Jobs', level: 1 })).toBeVisible();
    // The page itself does not scroll sideways; the table does, in its card.
    const wide = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
    expect(wide).toBe(false);
    await expectAccessible(page, 'the Jobs tool at 390 px');
});
