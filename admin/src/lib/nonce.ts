// cspNonce is the nonce of the page's Content-Security-Policy (the server
// writes it on <meta property="csp-nonce">, docs/security/csp.md). The
// admin's policy lets only elements with it run or style the page, so a
// library that adds a <style> element (Inertia's progress bar, the rich
// text editor) is given it. The browser hides it from getAttribute; the
// nonce property still has it.
export const cspNonce: string | undefined =
    document.querySelector<HTMLMetaElement>('meta[property="csp-nonce"]')?.nonce || undefined;
