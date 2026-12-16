import { createContext, useContext, useEffect } from 'react';

// A page may hold the list column folded for as long as it needs the room,
// without changing the choice the user made with its toggle (ADR 0032, note
// of 2026-12-15: Preview on a laptop-width window). Studio provides it;
// letting go shows the column again if the user had it shown. Unfolding it
// by hand while it is held makes that the user's choice.
export const ListFoldContext = createContext<(held: boolean) => void>(() => undefined);

// Below this window width, Preview folds the list column: 2xl in Tailwind.
export const laptopWidth = 1536;

export function useFoldListColumn(active: boolean) {
    const hold = useContext(ListFoldContext);
    useEffect(() => {
        if (!active) {
            return;
        }
        hold(true);
        return () => hold(false);
    }, [active, hold]);
}
