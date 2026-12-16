// The last page of the admin that opened, kept for this tab, so an error
// page (a page the person may not see, such as while viewing the admin as
// someone else) can offer the way back to it.
const key = 'pannier.lastPage';

export function rememberPage(url: string) {
    try {
        sessionStorage.setItem(key, url);
    } catch {
        // Without storage the error page offers only the home page.
    }
}

// lastPage returns that page's address, or null when there is none or it
// is the page on view.
export function lastPage(): string | null {
    try {
        const url = sessionStorage.getItem(key);
        const here = window.location.pathname + window.location.search;
        return url && url !== here ? url : null;
    } catch {
        return null;
    }
}
