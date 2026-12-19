// Fernhallow House's booking pages, made a little easier with JavaScript.
// Every step works without it: this only adds to the plain forms.
//
// On the first step (form[data-calendar], partials/datesform.html) it
// shows a calendar instead of the two date fields: one month on a phone,
// two side by side on a wider screen. The guest picks the day they arrive,
// then the day they leave; the nights show as they go. Days no room is
// free for the party are struck through, past days are greyed, and a day
// to leave is offered only when one room is free every night until then,
// within the longest stay. The days chosen go into the same date fields,
// so the form sends what it sends without the script, and the rooms step
// checks them again.
//
// The calendar is a grid (WAI-ARIA's date picker): one day is in the tab
// order, the arrow keys move a day or a week, Home and End to the week's
// start and end, Page Up and Page Down a month (with Shift, a year), Enter
// or Space chooses. Each day's name is the full date and what it is
// ("Friday 20 December 2026, check-in"), and a polite live region says what
// is chosen.
//
// On the room step (form[data-rooms]) it fills in "Your stay" and the
// bar at the foot of the form on a phone as soon as a room is chosen.
(() => {
    'use strict';

    const DAY = 86400000;
    const parse = (s) => {
        const [y, m, d] = s.split('-').map(Number);
        return Date.UTC(y, m - 1, d);
    };
    const iso = (t) => new Date(t).toISOString().slice(0, 10);
    const fill = (s, args) => s.replace(/\{(\w+)\}/g, (all, k) => (k in args ? args[k] : all));
    const el = (tag, attrs = {}, ...kids) => {
        const e = document.createElement(tag);
        for (const [k, v] of Object.entries(attrs)) {
            if (v === false || v == null) continue;
            if (k === 'class') e.className = v;
            else if (k === 'text') e.textContent = v;
            else e.setAttribute(k, v === true ? '' : v);
        }
        e.append(...kids);
        return e;
    };

    function calendar(form) {
        const box = form.querySelector('.cal');
        const dataEl = box && box.querySelector('.cal-data');
        const inField = form.querySelector('#check_in');
        const outField = form.querySelector('#check_out');
        const guestsField = form.querySelector('#guests');
        if (!dataEl || !inField || !outField) return;
        let data;
        try {
            data = JSON.parse(dataEl.textContent);
        } catch {
            return;
        }
        const s = {};
        for (const [k, v] of Object.entries(box.dataset)) if (k.startsWith('s')) s[k[1].toLowerCase() + k.slice(2)] = v;
        const locale = box.dataset.locale || 'en-GB';
        const fmt = (opts) => new Intl.DateTimeFormat(locale, { timeZone: 'UTC', ...opts });
        const longDay = fmt({ weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
        const shortDay = fmt({ weekday: 'short', day: 'numeric', month: 'short' });
        const dayMonth = fmt({ day: 'numeric', month: 'short' });
        const monthName = fmt({ month: 'long', year: 'numeric' });
        const weekday = fmt({ weekday: 'short' });
        const weekdayLong = fmt({ weekday: 'long' });
        const nightsText = (n) => (n === 1 ? s.nightOne : fill(s.nights, { nights: n }));

        const from = parse(data.from);
        const last = parse(data.last);
        const maxN = data.max;
        const end = last + maxN * DAY; // the last day a stay may end
        const nightsKnown = data.rooms.length ? data.rooms[0].f.length : 0;
        const idx = (t) => Math.round((t - from) / DAY);
        const firstMonth = Date.UTC(new Date(from).getUTCFullYear(), new Date(from).getUTCMonth(), 1);
        const lastMonth = Date.UTC(new Date(end).getUTCFullYear(), new Date(end).getUTCMonth(), 1);
        const addMonths = (t, n) => {
            const d = new Date(t);
            return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, 1);
        };
        const monthOf = (t) => addMonths(t, 0);

        const fieldDay = (f) => (/^\d{4}-\d{2}-\d{2}$/.test(f.value) ? parse(f.value) : null);
        let inT = fieldDay(inField);
        let outT = fieldDay(outField);
        if (inT != null && outT != null && outT <= inT) outT = null;
        let hover = null;
        let focusT = null;
        let view = monthOf(inT != null && inT >= from ? inT : from);
        const wide = window.matchMedia('(min-width: 48rem)');
        const months = () => (wide.matches ? 2 : 1);

        const guests = () => Number(guestsField && guestsField.value) || 1;
        const rooms = () => data.rooms.filter((r) => r.s >= guests());
        // A night is free when a room that sleeps the party is free then.
        const nightFree = (t) => {
            const i = idx(t);
            return i >= 0 && i < nightsKnown && rooms().some((r) => r.f[i] === '1');
        };
        const canIn = (t) => t >= from && t <= last && nightFree(t);
        // The last day a stay from t may end: the longest run of free
        // nights in one room that sleeps the party, within the longest stay.
        const lastOut = (t) => {
            const a = idx(t);
            let best = 0;
            for (const r of rooms()) {
                let n = 0;
                while (n < maxN && a + n < nightsKnown && r.f[a + n] === '1') n++;
                best = Math.max(best, n);
            }
            return best ? t + best * DAY : null;
        };
        const canOut = (a, t) => {
            const l = lastOut(a);
            return l != null && t > a && t <= l;
        };
        const picking = () => inT != null && outT == null;

        // The parts: the chosen days above, the months, the key and status.
        const tiles = el('div', { class: 'cal-tiles', 'aria-hidden': 'true' });
        const tileIn = el('span', { class: 'cal-tile-v' });
        const tileOut = el('span', { class: 'cal-tile-v' });
        const tileNights = el('span', { class: 'cal-nights' });
        tiles.append(
            el('span', { class: 'cal-tile' }, el('span', { class: 'cal-tile-l', text: s.checkIn }), tileIn),
            el('span', { class: 'cal-arrow', text: '→' }),
            el('span', { class: 'cal-tile' }, el('span', { class: 'cal-tile-l', text: s.checkOut }), tileOut),
            tileNights,
        );
        const prev = el('button', { type: 'button', class: 'cal-nav cal-prev', 'aria-label': s.prev }, '‹');
        const next = el('button', { type: 'button', class: 'cal-nav cal-next', 'aria-label': s.next }, '›');
        const monthsBox = el('div', { class: 'cal-months' });
        const status = el('p', { class: 'cal-status', role: 'status', 'aria-live': 'polite' });
        const clear = el('button', { type: 'button', class: 'cal-clear', text: s.clear });
        const key = el(
            'ul',
            { class: 'cal-key', 'aria-hidden': 'true' },
            el('li', {}, el('span', { class: 'k k-free' }), s.keyFree),
            el('li', {}, el('span', { class: 'k k-stay' }), s.keyStay),
            el('li', {}, el('span', { class: 'k k-full' }), s.keyFull),
        );
        const panel = el(
            'div',
            { class: 'cal-panel', role: 'group', 'aria-label': s.label },
            el('div', { class: 'cal-head' }, prev, next),
            monthsBox,
            el('div', { class: 'cal-foot' }, key, clear),
        );
        // The guests sit beside the days chosen, before the calendar that
        // depends on them.
        const top = el('div', { class: 'cal-top' }, tiles);
        const guestsBox = guestsField && guestsField.closest('.field');
        if (guestsBox) top.append(guestsBox);
        box.append(top, panel, status);
        const bar = form.querySelector('[data-live=bar]');

        // Errors the server gave the date fields move under the calendar.
        for (const id of ['check_in-error', 'check_out-error']) {
            const err = document.getElementById(id);
            if (err) box.append(err);
        }

        function sync() {
            inField.value = inT != null ? iso(inT) : '';
            outField.value = outT != null ? iso(outT) : '';
            tileIn.textContent = inT != null ? shortDay.format(inT) : s.choose;
            tileOut.textContent = outT != null ? shortDay.format(outT) : s.choose;
            tiles.classList.toggle('has-in', inT != null);
            tiles.classList.toggle('has-out', outT != null);
            const n = inT != null && outT != null ? Math.round((outT - inT) / DAY) : 0;
            tileNights.textContent = n ? nightsText(n) : '';
            if (bar) bar.textContent = n ? `${dayMonth.format(inT)} – ${dayMonth.format(outT)} · ${nightsText(n)}` : '';
        }

        function say(msg) {
            status.textContent = msg;
        }

        function stateMessage() {
            if (inT == null) return s.pickIn;
            if (outT == null) return fill(s.pickOut, { date: longDay.format(inT) });
            return fill(s.range, { in: longDay.format(inT), out: longDay.format(outT), nights: nightsText(Math.round((outT - inT) / DAY)) });
        }

        // What a day is now: whether it can be chosen, and its classes and
        // name.
        function dayState(t) {
            const parts = [longDay.format(t)];
            const cls = ['cal-day'];
            let ok;
            const full = t >= from && t <= last && !nightFree(t);
            if (picking() && t > inT) {
                ok = canOut(inT, t);
                if (ok && full) {
                    cls.push('is-outonly');
                    parts.push(s.outOnly);
                }
            } else {
                ok = canIn(t);
            }
            if (t === inT) {
                cls.push('is-in');
                if (outT != null || (hover != null && hover > inT && canOut(inT, hover))) cls.push('is-joined');
                parts.push(s.in);
            } else if (t === outT) {
                cls.push('is-out');
                parts.push(s.out);
            } else if (inT != null && outT != null && t > inT && t < outT) {
                cls.push('is-range');
                parts.push(s.stay);
            } else if (picking() && hover != null && t > inT && t <= hover && canOut(inT, hover)) {
                cls.push(t === hover ? 'is-hover-end' : 'is-hover');
            }
            if (!ok && t !== inT && t !== outT) {
                if (full && !(picking() && t > inT && canOut(inT, t))) {
                    cls.push('is-full');
                    parts.push(s.full);
                } else {
                    cls.push('is-off');
                    parts.push(s.off);
                }
            }
            if (t === from) cls.push('is-today');
            return { ok, cls: cls.join(' '), label: parts.join(', ') };
        }

        function render() {
            monthsBox.replaceChildren();
            const count = months();
            if (view > addMonths(lastMonth, 1 - count)) view = Math.max(firstMonth, addMonths(lastMonth, 1 - count));
            if (view < firstMonth) view = firstMonth;
            prev.disabled = view <= firstMonth;
            next.disabled = addMonths(view, count - 1) >= lastMonth;
            const shownFirst = view;
            const shownLast = addMonths(view, count) - DAY;
            if (focusT == null || focusT < shownFirst || focusT > shownLast) {
                focusT = [inT, outT, from].find((t) => t != null && t >= shownFirst && t <= shownLast) ?? shownFirst;
            }
            for (let m = 0; m < count; m++) {
                const start = addMonths(view, m);
                const titleId = `cal-title-${m}`;
                const table = el('table', { class: 'cal-grid', role: 'grid', 'aria-labelledby': titleId });
                const head = el('tr');
                for (let d = 0; d < 7; d++) {
                    const t = Date.UTC(2024, 0, 1 + d); // a Monday
                    head.append(el('th', { scope: 'col', abbr: weekdayLong.format(t) }, weekday.format(t).slice(0, 2)));
                }
                table.append(el('thead', {}, head));
                const body = el('tbody');
                const days = Math.round((addMonths(start, 1) - start) / DAY);
                const lead = (new Date(start).getUTCDay() + 6) % 7; // Monday first
                let row = el('tr');
                for (let i = 0; i < lead; i++) row.append(el('td', { class: 'cal-pad' }));
                for (let d = 0; d < days; d++) {
                    const t = start + d * DAY;
                    const st = dayState(t);
                    const selected = st.cls.includes('is-in') || st.cls.includes('is-out') || st.cls.includes('is-range');
                    const btn = el(
                        'button',
                        {
                            type: 'button',
                            class: st.cls,
                            'data-date': iso(t),
                            tabindex: t === focusT ? '0' : '-1',
                            'aria-label': st.label,
                            'aria-disabled': st.ok ? false : 'true',
                        },
                        String(d + 1),
                    );
                    row.append(el('td', { 'aria-selected': selected ? 'true' : false }, btn));
                    if ((lead + d) % 7 === 6) {
                        body.append(row);
                        row = el('tr');
                    }
                }
                if (row.children.length) {
                    while (row.children.length < 7) row.append(el('td', { class: 'cal-pad' }));
                    body.append(row);
                }
                table.append(body);
                monthsBox.append(
                    el('div', { class: 'cal-month' }, el('h3', { class: 'cal-title', id: titleId, text: monthName.format(start) }), table),
                );
            }
        }

        // restyle refreshes the days' state without rebuilding the grid,
        // for the hover preview.
        function restyle() {
            for (const btn of monthsBox.querySelectorAll('.cal-day')) {
                const st = dayState(parse(btn.dataset.date));
                btn.className = st.cls;
            }
        }

        function focusDay(t, moveFocus = true) {
            t = Math.min(Math.max(t, firstMonth), addMonths(lastMonth, 1) - DAY);
            focusT = t;
            const count = months();
            if (t < view || t >= addMonths(view, count)) {
                view = t < view ? monthOf(t) : addMonths(monthOf(t), 1 - count);
            }
            render();
            if (moveFocus) monthsBox.querySelector(`[data-date="${iso(t)}"]`)?.focus();
        }

        function choose(t) {
            const st = dayState(t);
            if (picking() && t > inT) {
                if (canOut(inT, t)) {
                    outT = t;
                } else if (canIn(t)) {
                    inT = t;
                } else {
                    // Too far to leave on, and no day to arrive either.
                    say(s.tooLong);
                    return;
                }
            } else if (canIn(t)) {
                inT = t;
                outT = null;
            } else {
                say(`${st.label}.`);
                return;
            }
            hover = null;
            sync();
            focusDay(t);
            say(stateMessage());
        }

        monthsBox.addEventListener('click', (e) => {
            const btn = e.target.closest('.cal-day');
            if (btn) choose(parse(btn.dataset.date));
        });
        monthsBox.addEventListener('pointerover', (e) => {
            const btn = e.target.closest('.cal-day');
            if (!picking() || e.pointerType === 'touch') return;
            const t = btn ? parse(btn.dataset.date) : null;
            if (t !== hover) {
                hover = t;
                restyle();
            }
        });
        monthsBox.addEventListener('pointerleave', () => {
            if (hover != null) {
                hover = null;
                restyle();
            }
        });
        monthsBox.addEventListener('keydown', (e) => {
            const btn = e.target.closest('.cal-day');
            if (!btn) return;
            const t = parse(btn.dataset.date);
            const d = new Date(t);
            const dow = (d.getUTCDay() + 6) % 7;
            const sameDay = (m) => {
                const x = new Date(addMonths(t, m));
                const days = new Date(Date.UTC(x.getUTCFullYear(), x.getUTCMonth() + 1, 0)).getUTCDate();
                return Date.UTC(x.getUTCFullYear(), x.getUTCMonth(), Math.min(d.getUTCDate(), days));
            };
            const moves = {
                ArrowLeft: () => t - DAY,
                ArrowRight: () => t + DAY,
                ArrowUp: () => t - 7 * DAY,
                ArrowDown: () => t + 7 * DAY,
                Home: () => t - dow * DAY,
                End: () => t + (6 - dow) * DAY,
                PageUp: () => sameDay(e.shiftKey ? -12 : -1),
                PageDown: () => sameDay(e.shiftKey ? 12 : 1),
            };
            if (moves[e.key]) {
                e.preventDefault();
                focusDay(moves[e.key]());
                if (picking() && !e.shiftKey) {
                    hover = focusT;
                    restyle();
                }
            }
        });
        prev.addEventListener('click', () => {
            view = addMonths(view, -1);
            focusT = null;
            render();
            if (prev.disabled) next.focus();
        });
        next.addEventListener('click', () => {
            view = addMonths(view, 1);
            focusT = null;
            render();
            if (next.disabled) prev.focus();
        });
        clear.addEventListener('click', () => {
            inT = outT = hover = null;
            sync();
            render();
            say(stateMessage());
        });
        guestsField?.addEventListener('change', () => {
            // Fewer rooms sleep a bigger party: keep what still fits.
            if (inT != null && !canIn(inT)) inT = outT = null;
            else if (inT != null && outT != null && !canOut(inT, outT)) outT = null;
            sync();
            render();
            say(stateMessage());
        });
        wide.addEventListener?.('change', render);

        form.classList.add('has-cal');
        box.hidden = false;
        sync();
        render();
        status.textContent = stateMessage();
    }

    // The room step: "Your stay" and the phone's bar follow the room chosen.
    function rooms(form) {
        const summary = document.querySelector('[data-summary]');
        const bar = form.querySelector('[data-live=bar]');
        form.addEventListener('change', (e) => {
            const r = e.target;
            if (r.name !== 'room' || !r.checked) return;
            const d = r.dataset;
            if (bar) {
                bar.replaceChildren(el('b', { text: d.name }), ` · ${d.total}`);
            }
            if (!summary) return;
            const live = (name) => summary.querySelectorAll(`[data-live=${name}]`);
            for (const e of live('name')) e.textContent = d.name;
            for (const e of live('beds')) e.textContent = d.beds;
            for (const e of live('rate')) e.textContent = d.rate;
            for (const e of live('total')) e.textContent = d.total;
            for (const e of live('deposit')) e.textContent = d.deposit;
            for (const e of live('balance')) e.textContent = d.balance;
            for (const e of live('room')) e.hidden = false;
            for (const e of live('price')) e.hidden = false;
            for (const e of live('choose')) e.hidden = true;
            const room = summary.querySelector('[data-live=room]');
            let img = summary.querySelector('[data-live=photo]');
            if (d.photo && room) {
                if (!img) {
                    img = el('img', { 'data-live': 'photo', width: '64', height: '64', alt: '', decoding: 'async' });
                    room.prepend(img);
                }
                img.src = d.photo;
            } else if (img) {
                img.remove();
            }
        });
    }

    for (const f of document.querySelectorAll('form[data-calendar]')) calendar(f);
    for (const f of document.querySelectorAll('form[data-rooms]')) rooms(f);
})();
