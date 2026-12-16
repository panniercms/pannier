import type { Page } from '@playwright/test';

import { expect, settle, toasts } from './fixtures';

// Helpers for the comparison of versions (ADR 0024, note of 2026-12-15).

// record reads the editor's props of the page on view, as Inertia sends
// them: the record, its history.
export async function record(page: Page): Promise<{
    record: Record<string, unknown> & { id: string; _version: number };
    history: { number: number; op: string }[];
}> {
    return page.evaluate(async () => {
        const first = JSON.parse(document.querySelector('script[data-page]')?.textContent || '{}') as {
            version?: string;
        };
        const res = await fetch(location.pathname + location.search, {
            credentials: 'same-origin',
            headers: {
                'X-Inertia': 'true',
                'X-Inertia-Version': first.version ?? '',
                'X-Requested-With': 'XMLHttpRequest',
            },
        });
        const body = (await res.json()) as { props: { document: { record: never; history: never } } };
        return { record: body.props.document.record, history: body.props.document.history };
    });
}

// save writes fields of the record on view through the editor's own save
// (PATCH, as the form sends it), based on its latest save, and reloads.
export async function save(page: Page, values: Record<string, unknown>) {
    const { record: r, history } = await record(page);
    const base = history.find((v) => v.op === 'create' || v.op === 'update')?.number ?? r._version;
    const url = new URL(page.url()).pathname;
    const status = await page.evaluate(
        async ({ url, values }) => {
            const cookie = document.cookie.split('; ').find((c) => c.startsWith('XSRF-TOKEN='));
            const res = await fetch(url, {
                method: 'PATCH',
                credentials: 'same-origin',
                redirect: 'manual',
                headers: {
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-XSRF-TOKEN': cookie ? decodeURIComponent(cookie.split('=')[1] ?? '') : '',
                },
                body: JSON.stringify(values),
            });
            return res.type === 'opaqueredirect' ? 303 : res.status;
        },
        { url, values: { ...values, _version: base } },
    );
    expect(status, 'the save').toBeLessThan(400);
    await page.reload();
    await settle(page);
}

// publish publishes the record on view from the editor.
export async function publish(page: Page) {
    await page
        .getByRole('button', { name: /^Publish/ })
        .first()
        .click();
    await expect(toasts(page).getByText(/(was )?published/)).toBeVisible();
    await page.reload();
    await settle(page);
}

const callout = (key: string, heading: string, text: string) => ({ _key: key, _type: 'callout', heading, text });

// calloutArticle makes an article with three callouts and publishes it
// (v1 live), then saves a draft in which the first callout was removed,
// the third moved to the top, and one added at the end, with the title
// changed. It returns the editor's address.
export async function calloutArticle(page: Page): Promise<string> {
    const title = `Callouts ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/articles/new');
    await settle(page);
    await page
        .getByRole('textbox', { name: /^Title/ })
        .first()
        .fill(title);
    await page.getByRole('button', { name: /^(Save|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/articles\/[0-9a-f-]{36}/);
    await settle(page);
    await save(page, {
        callouts: [
            callout('tipaaaaa', 'Tip', 'Read the first article.'),
            callout('warnbbbb', 'Warning', 'Back up first.'),
            callout('notecccc', 'Note', 'It takes ten minutes.'),
        ],
    });
    await publish(page);
    await save(page, {
        title: `${title}, revised`,
        callouts: [
            callout('notecccc', 'Note', 'It takes ten minutes.'),
            callout('warnbbbb', 'Warning', 'Back up everything first.'),
            callout('extradd1', 'Extra', 'One more thing.'),
        ],
    });
    return new URL(page.url()).pathname;
}
