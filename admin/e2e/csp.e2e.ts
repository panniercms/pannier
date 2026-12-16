import { expect, test } from './fixtures';

// The admin's Content-Security-Policy (docs/security/csp.md). Every test
// fails on a violation (fixtures.ts); these check that the policy is there
// and that it would catch one.
test('the admin sends a nonce-based policy and blocks injected code', async ({ page, contentSecurityPolicy }) => {
    const response = await page.goto('/admin');
    const policy = response?.headers()['content-security-policy'] ?? '';
    expect(policy).toMatch(/script-src 'self' 'nonce-[A-Za-z0-9]+'/);
    expect(policy).not.toContain('unsafe-inline');

    // Code that slipped into the page without the nonce does not run.
    const ran = await page.evaluate(async () => {
        const seen = new Promise<string>((resolve) =>
            document.addEventListener('securitypolicyviolation', (e) => resolve(e.effectiveDirective), {
                once: true,
            }),
        );
        const holder = document.createElement('div');
        holder.innerHTML = '<img src="x" onerror="window.__injected = true">';
        document.body.append(holder);
        const directive = await seen;
        holder.remove();
        return { directive, injected: (window as unknown as { __injected?: boolean }).__injected === true };
    });
    expect(ran).toEqual({ directive: 'script-src-attr', injected: false });
    // The fixture saw it too, so a violation anywhere else fails its test;
    // this one was on purpose.
    await expect.poll(() => contentSecurityPolicy.some((v) => v.includes('script-src-attr'))).toBe(true);
    contentSecurityPolicy.length = 0;
});
