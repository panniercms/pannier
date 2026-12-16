import { useCallback, useEffect, useState } from 'react';

export type Theme = 'light' | 'dark' | 'system';

const key = 'pannier.theme';

function read(): Theme {
    try {
        const saved = localStorage.getItem(key);
        return saved === 'light' || saved === 'dark' ? saved : 'system';
    } catch {
        return 'system';
    }
}

function apply(theme: Theme) {
    const dark = theme === 'dark' || (theme === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
    document.documentElement.classList.toggle('dark', dark);
}

// useTheme returns the chosen theme and a setter that saves it. The root
// view applies the saved theme before the first paint.
export function useTheme(): [Theme, (theme: Theme) => void] {
    const [theme, setTheme] = useState<Theme>(read);

    useEffect(() => {
        apply(theme);
        if (theme !== 'system') {
            return;
        }
        const media = matchMedia('(prefers-color-scheme: dark)');
        const follow = () => apply('system');
        media.addEventListener('change', follow);
        return () => media.removeEventListener('change', follow);
    }, [theme]);

    const choose = useCallback((next: Theme) => {
        try {
            if (next === 'system') {
                localStorage.removeItem(key);
            } else {
                localStorage.setItem(key, next);
            }
        } catch {
            // Private windows may refuse storage; the choice lasts this visit.
        }
        setTheme(next);
    }, []);

    return [theme, choose];
}
