// The rows global-setup.ts puts in the redirects' log of missing pages
// (ADR 0033), as stored: percent-encoded.
export const missingPages = {
    upload: '/wp-content/uploads/2024/05/pool.jpg',
    room: '/our-rooms/orchard-room',
    cafe: '/caf%C3%A9-menu',
    // A right-to-left override, which would show "/xexe.jpg" decoded.
    hostile: '/x%E2%80%AEgpj.exe',
    long: '/archive/' + 'a-very-long-old-address-'.repeat(16) + 'end',
    spanish: '/es/casas/la-villa',
    ignored: '/feed/rss2',
};
