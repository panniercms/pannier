import { expect, expectAccessible, settle, signInWithForm, test, toasts } from './fixtures';

// Field rules (ADR 0043, phase 1): the roles matrix unfolds a collection
// into its fields with Editable, Read-only and Hidden, and the editor of a
// user with that role shows the read-only field locked, with its reason,
// and leaves the hidden one out.

test('the matrix sets field rules that the editor then follows', async ({ page, browser, baseURL }) => {
    // An author of this test's own, so no other test has it open (presence
    // would show the other person on both pages).
    const authorName = `Field rules ${Math.random().toString(36).slice(2, 7)}`;
    await page.goto('/admin/collections/authors/new');
    await settle(page);
    await page.getByRole('textbox', { name: /^Name/ }).first().fill(authorName);
    await page.getByRole('textbox', { name: 'Biography' }).fill('Writes about permissions.');
    await page.getByRole('button', { name: /^(Save|Create|Create draft)$/ }).click();
    await page.waitForURL(/\/admin\/collections\/authors\/[0-9a-f-]{36}/);
    const authorURL = new URL(page.url()).pathname;

    await page.goto('/admin/roles/fielder');
    await settle(page);
    const toggle = page.locator('button[aria-controls="fields-authors"]');
    await expect(toggle).toHaveText(/^Fields$/);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    // By keyboard: the disclosure opens with Enter.
    await toggle.focus();
    await page.keyboard.press('Enter');
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const rows = page.locator('#fields-authors');
    await expect(rows.getByRole('table', { name: 'What this role may do with each field of Authors' })).toBeVisible();

    // The title-like field that names records cannot be hidden.
    const name = rows.getByRole('radiogroup', { name: 'Name', exact: true });
    await expect(name.getByRole('radio', { name: 'Hidden' })).toBeDisabled();

    await rows
        .getByRole('radiogroup', { name: 'Biography', exact: true })
        .getByRole('radio', { name: 'Read-only' })
        .check();
    // Arrow keys move within a radio group.
    const expertise = rows.getByRole('radiogroup', { name: 'Expertise', exact: true });
    await expertise.getByRole('radio', { name: 'Editable' }).focus();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(expertise.getByRole('radio', { name: 'Hidden' })).toBeChecked();
    await expect(toggle).toHaveText(/Fields, 2 limited/);
    await expectAccessible(page, 'the roles matrix with a collection’s fields open');

    await page.getByRole('button', { name: /^Save/ }).click();
    await expect(toasts(page).getByText('Saved. The change applies at once.')).toBeVisible();

    // Fran has the role.
    const context = await browser.newContext({ storageState: { cookies: [], origins: [] }, baseURL });
    const fran = await context.newPage();
    await signInWithForm(fran, 'fran@example.com');
    await fran.goto(authorURL);
    await settle(fran);

    const bio = fran.getByRole('textbox', { name: 'Biography' });
    await expect(bio).toHaveAttribute('readonly', '');
    await expect(bio).toHaveAttribute('aria-readonly', 'true');
    await expect(bio).toBeEnabled();
    await expect(bio).toHaveAccessibleDescription(/The Fielder role may read Biography but not change it\./);
    await expect(fran.getByText('The Fielder role may read Biography but not change it.')).toBeVisible();
    await expect(fran.getByText('Expertise', { exact: true })).toHaveCount(0);
    // Typing changes nothing, and the editor still saves other fields.
    await expect(bio).toHaveValue('Writes about permissions.');
    await bio.focus();
    await fran.keyboard.type('more');
    await expect(bio).toHaveValue('Writes about permissions.');
    await expectAccessible(fran, 'the editor with a read-only field and a hidden one');
    await context.close();

    // Put the role back for other runs.
    await page.reload();
    await page.locator('button[aria-controls="fields-authors"]').click();
    const back = page.locator('#fields-authors');
    await back
        .getByRole('radiogroup', { name: 'Biography', exact: true })
        .getByRole('radio', { name: 'Editable' })
        .check();
    await back
        .getByRole('radiogroup', { name: 'Expertise', exact: true })
        .getByRole('radio', { name: 'Editable' })
        .check();
    await page.getByRole('button', { name: /^Save/ }).click();
    await expect(toasts(page).getByText('Saved. The change applies at once.')).toBeVisible();
});
