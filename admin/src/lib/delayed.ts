import { router } from '@inertiajs/react';
import { useEffect, useRef, useState } from 'react';

// A loading state that shows at once and goes a moment later flickers on a
// fast answer. delayedFlag turns "loading" into "show the skeleton": it says
// so only once loading has lasted `delay` ms, and once shown it stays at
// least `minimum` ms, so a skeleton is either not seen at all or seen long
// enough to read as a pause rather than a flash.

export interface DelayedFlagOptions {
    // How long loading must last before the flag goes up.
    delay?: number;
    // How long the flag stays up at least, once up.
    minimum?: number;
}

export const skeletonDelay = 150;
export const skeletonMinimum = 320;

export interface DelayedFlag {
    // set tells it whether loading is going on now.
    set(active: boolean): void;
    // dispose cancels any timer, for a component that goes away.
    dispose(): void;
}

// delayedFlag calls onChange with true when the flag goes up and false
// when it comes down. It is the timing of useDelayedFlag without React.
export function delayedFlag(
    onChange: (shown: boolean) => void,
    { delay = skeletonDelay, minimum = skeletonMinimum }: DelayedFlagOptions = {},
): DelayedFlag {
    let active = false;
    let shown = false;
    let shownAt = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const clear = () => {
        if (timer !== undefined) {
            clearTimeout(timer);
            timer = undefined;
        }
    };

    return {
        set(next) {
            if (next === active) {
                return;
            }
            active = next;
            clear();
            if (next) {
                // Loading again while still shown keeps it up.
                if (!shown) {
                    timer = setTimeout(() => {
                        timer = undefined;
                        shown = true;
                        shownAt = Date.now();
                        onChange(true);
                    }, delay);
                }
                return;
            }
            if (!shown) {
                return;
            }
            const hide = () => {
                timer = undefined;
                shown = false;
                onChange(false);
            };
            const left = minimum - (Date.now() - shownAt);
            if (left > 0) {
                timer = setTimeout(hide, left);
            } else {
                hide();
            }
        },
        dispose: clear,
    };
}

// useDelayedFlag is true while a skeleton should show for `active`: from
// `delay` ms after it starts, until it ends and the skeleton has been up
// `minimum` ms. The options are read once.
export function useDelayedFlag(active: boolean, options?: DelayedFlagOptions): boolean {
    const [shown, setShown] = useState(false);
    const flag = useRef<DelayedFlag | null>(null);
    const initial = useRef(options);
    useEffect(() => {
        const f = delayedFlag(setShown, initial.current);
        flag.current = f;
        return () => {
            f.dispose();
            flag.current = null;
        };
    }, []);
    useEffect(() => {
        flag.current?.set(active);
    }, [active]);
    return shown;
}

// useReloading is true while an Inertia visit that reloads `prop` (a visit
// with `only: [prop, …]`, such as a search, a filter or another page of a
// list) is on its way. A visit that a newer one interrupts finishes too,
// so the flag never sticks.
export function useReloading(prop: string): boolean {
    const [count, setCount] = useState(0);
    useEffect(() => {
        const pending = new Set<object>();
        const reloads = (visit: { only: string[] }) => visit.only.includes(prop);
        const offStart = router.on('start', (event) => {
            if (reloads(event.detail.visit)) {
                pending.add(event.detail.visit);
                setCount(pending.size);
            }
        });
        const offFinish = router.on('finish', (event) => {
            if (pending.delete(event.detail.visit)) {
                setCount(pending.size);
            }
        });
        return () => {
            offStart();
            offFinish();
        };
    }, [prop]);
    return count > 0;
}
