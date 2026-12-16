import type { BrowserContext, Page } from '@playwright/test';

import { expect, expectAccessible, settle, test } from './fixtures';

// Captcha for forms (ADR 0034, phase 3). The reference app runs with a
// stand-in provider that looks like Cloudflare Turnstile to the page and
// asks no one on the server (app/content/captcha.go). Its seeder makes a
// Newsletter form whose Captcha box is ticked, on /pages/newsletter. No
// test reaches Cloudflare: every request off the test server is refused,
// and Turnstile's script is answered with a small fake of its explicit
// rendering API.

const turnstileScript = /^https:\/\/challenges\.cloudflare\.com\/turnstile\/v0\/api\.js/;

// The fake draws a labelled box; ticking it puts Cloudflare's dummy token,
// which the stand-in provider passes, in the widget's hidden input.
// window.pannierFakeToken changes the token, to play an outage.
const fakeTurnstile = `
window.turnstile = {
  render: function (el, o) {
    var id = 'fake-turnstile-' + Math.random().toString(36).slice(2);
    var box = document.createElement('input');
    box.type = 'checkbox';
    box.id = id;
    var label = document.createElement('label');
    label.htmlFor = id;
    label.textContent = 'Verify you are human';
    var token = document.createElement('input');
    token.type = 'hidden';
    token.name = o['response-field-name'] || 'cf-turnstile-response';
    box.addEventListener('change', function () {
      token.value = box.checked ? (window.pannierFakeToken || 'XXXX.DUMMY.TOKEN.XXXX') : '';
      if (box.checked && o.callback) o.callback(token.value);
    });
    el.append(box, label, token);
  },
};
(function () {
  var src = document.currentScript && document.currentScript.src;
  var m = src && /[?&]onload=([^&]+)/.exec(src);
  if (m && typeof window[m[1]] === 'function') window[m[1]]();
})();
`;

// offline refuses every request that leaves the test server, and answers
// Turnstile's script with the fake, or refuses it too when down is true.
// It returns the list of Turnstile script requests the page made.
async function offline(context: BrowserContext, baseURL: string, down = false): Promise<string[]> {
    const requested: string[] = [];
    await context.route(
        (url) => !url.href.startsWith(baseURL),
        (route) => {
            const url = route.request().url();
            if (turnstileScript.test(url)) {
                requested.push(url);
                return down
                    ? route.abort('connectionrefused')
                    : route.fulfill({ status: 200, contentType: 'text/javascript', body: fakeTurnstile });
            }
            return route.abort('blockedbyclient');
        },
    );
    return requested;
}

test('the System page says which captcha forms use, without its secret', async ({ page }) => {
    await page.goto('/admin/system');
    const forms = page.getByRole('region', { name: 'Forms' });
    await expect(forms.getByText('Cloudflare Turnstile')).toBeVisible();
    await expect(forms.getByText('1x00000000000000000000AA')).toBeVisible();
    await expect(forms.getByText(/script-src https:\/\/challenges\.cloudflare\.com/)).toBeVisible();
    await expectAccessible(page, 'the System page with a captcha');
});

test('a form has a Captcha box that names the provider', async ({ page }) => {
    await page.goto('/admin/collections/forms');
    await page.getByText('Newsletter').first().click();
    await page.waitForURL(/\/admin\/collections\/forms\/[0-9a-f-]{36}/);
    await settle(page);
    const box = page.getByRole('switch', { name: 'Captcha' });
    await expect(box).toBeChecked();
    await expect(box).toHaveAccessibleDescription(/with Cloudflare Turnstile before the form is sent/);
    await expectAccessible(page, 'a form with a captcha');
});

test.describe('the public form with a captcha', () => {
    test.use({ storageState: { cookies: [], origins: [] } });

    async function fillNewsletter(page: Page) {
        await page.getByRole('textbox', { name: /Email/ }).fill('ada@example.com');
        await page.getByRole('checkbox', { name: /I agree/ }).check();
    }

    test('draws the widget, says when it was skipped, and sends once it passes', async ({ browser, baseURL }) => {
        const context = await browser.newContext({ baseURL });
        const requested = await offline(context, baseURL!);
        const page = await context.newPage();

        // A page whose form asks for no captcha loads no provider script.
        await page.goto('/pages/contact');
        await settle(page);
        expect(requested).toHaveLength(0);

        await page.goto('/pages/newsletter');
        const captcha = page.getByRole('group', { name: 'Check that you are not a robot' });
        await expect(captcha.getByRole('checkbox', { name: 'Verify you are human' })).toBeVisible();
        expect(requested).toHaveLength(1);
        await expectAccessible(page, 'a form with a captcha');

        // Sent without the check: the error is listed, tied to the captcha,
        // and the captcha has the focus.
        await fillNewsletter(page);
        await page.getByRole('button', { name: 'Sign up' }).click();
        await page.waitForLoadState('load');
        await expect(page.getByRole('heading', { name: 'There is a problem' })).toBeVisible();
        await expect(
            page.getByRole('link', { name: 'Check that you are not a robot: Please confirm you are not a robot.' }),
        ).toBeVisible();
        const again = page.getByRole('group', { name: 'Check that you are not a robot' });
        await expect(again).toBeFocused();
        await expect(again).toHaveAccessibleDescription('Please confirm you are not a robot.');
        await expectAccessible(page, 'a form whose captcha was skipped');

        // The check passes: the confirmation.
        await fillNewsletter(page);
        await again.getByRole('checkbox', { name: 'Verify you are human' }).check();
        await page.getByRole('button', { name: 'Sign up' }).click();
        await expect(page.getByText('Thank you. The next issue is on its way to you.')).toBeVisible();
        await context.close();
    });

    test('says so when the provider cannot be reached from the browser', async ({ browser, baseURL }) => {
        const context = await browser.newContext({ baseURL });
        await offline(context, baseURL!, true);
        const page = await context.newPage();
        await page.goto('/pages/newsletter');
        await expect(page.getByRole('status')).toHaveText(
            'The check that you are not a robot did not load. Reload the page to try again; if it still does not appear, try again later.',
        );
        await expectAccessible(page, 'a form whose captcha did not load');
        await context.close();
    });

    test('keeps the submission when the provider cannot check it', async ({ browser, baseURL }) => {
        const context = await browser.newContext({ baseURL });
        await offline(context, baseURL!);
        const page = await context.newPage();
        await page.goto('/pages/newsletter');
        // The stand-in provider plays an outage for this token: the
        // visitor is thanked, and the submission is kept as spam.
        await page.evaluate(
            () => ((window as unknown as { pannierFakeToken: string }).pannierFakeToken = 'unavailable'),
        );
        await fillNewsletter(page);
        await page.getByRole('checkbox', { name: 'Verify you are human' }).check();
        await page.getByRole('button', { name: 'Sign up' }).click();
        await expect(page.getByText('Thank you. The next issue is on its way to you.')).toBeVisible();
        await context.close();
    });
});
