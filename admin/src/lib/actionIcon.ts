import {
    Archive,
    Ban,
    Check,
    CheckCheck,
    CircleX,
    Copy,
    CreditCard,
    Flag,
    LogIn,
    LogOut,
    Printer,
    RefreshCw,
    RotateCcw,
    Send,
    Truck,
    Undo2,
    type LucideIcon,
} from 'lucide-react';

import { icons } from '@/lib/collectionIcon';

// The line icon of a record action (ADR 0050): one of the icons for things
// done to a record, exactly schema.ActionIcons (schema/icon.go), which a Go
// test keeps in step with this object, or one of a collection's icons.
export const actionIcons: Record<string, LucideIcon> = {
    check: Check,
    'check-check': CheckCheck,
    'log-in': LogIn,
    'log-out': LogOut,
    'circle-x': CircleX,
    ban: Ban,
    send: Send,
    truck: Truck,
    'undo-2': Undo2,
    'refresh-cw': RefreshCw,
    archive: Archive,
    flag: Flag,
    copy: Copy,
    printer: Printer,
    'credit-card': CreditCard,
    'rotate-ccw': RotateCcw,
};

// actionIcon is the icon an action names, or undefined for none.
export function actionIcon(name: string): LucideIcon | undefined {
    if (Object.hasOwn(actionIcons, name)) {
        return actionIcons[name];
    }
    return Object.hasOwn(icons, name) ? icons[name] : undefined;
}
