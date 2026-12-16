import { expect, expectAccessible, settle, test } from './fixtures';

// Labels a developer writes, in the editor's language (ADR 0036, phase 3).
// The reference app translates its labels in app/lang/fr.json, de.json
// and es.json. The test admin's language is "Automatic", so a browser that
// asks for French gets the admin in French without changing the account
// other tests share.

test.use({ locale: 'fr-FR' });

test('a French admin shows the collections and fields in French', async ({ page }) => {
    await page.goto('/admin/collections/articles');
    await settle(page);
    await expect(page.locator('html')).toHaveAttribute('lang', 'fr');

    // The rail and the list column, and the table's heading and columns.
    const nav = page.getByRole('navigation', { name: 'Navigation principale' });
    await expect(nav.getByRole('link', { name: 'Contenu' })).toHaveAttribute('aria-current', 'true');
    const list = page.getByRole('navigation', { name: 'Contenu', exact: true });
    await expect(list.getByRole('link', { name: /^Articles \d/ })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('heading', { name: 'Articles', level: 1 })).toBeVisible();
    await expect(page.getByRole('columnheader', { name: /Titre/ })).toBeVisible();
    await expectAccessible(page, 'the articles table in French');

    // The editor: field labels, help, and a tab and a section of the
    // application's.
    const href = await page.getByRole('link', { name: 'Notes on the Analytical Engine' }).first().getAttribute('href');
    await page.goto(href ?? '');
    await settle(page);
    await expect(page.getByRole('textbox', { name: /^Titre/ })).toBeVisible();
    await expect(page.getByText('Utilisé dans l’URL de l’article.', { exact: false })).toBeVisible();
    const media = page.getByRole('tab', { name: 'Médias', exact: true });
    await expect(media).toBeVisible();
    await expectAccessible(page, 'the article editor in French');
    await media.click();
    await expect(page.getByRole('heading', { name: 'Couverture' })).toBeVisible();
    await expectAccessible(page, 'the Media tab in French');
});
