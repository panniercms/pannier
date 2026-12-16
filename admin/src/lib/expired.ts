// pageExpiredEvent is dispatched on window when a form was sent with a
// token that no longer matches. A page that can say so calls
// preventDefault on it; otherwise the page reloads.
export const pageExpiredEvent = 'pannier:page-expired';
