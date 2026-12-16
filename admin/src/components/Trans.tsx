import { Fragment, type ReactNode } from 'react';

import { fill, template, type MessageKey, type Params } from '@/lib/i18n';

// A placeholder is replaced by a node; a tag wraps the text between
// <name>…</name> in markup.
type Values = Record<string, ReactNode | ((children: ReactNode) => ReactNode)>;

// Trans renders a translated sentence with markup inside it:
//
//   // "{actor} saved <b>v{number}</b> while you were editing"
//   <Trans
//     k="document.stale"
//     params={{ actor, number }}
//     values={{ b: (text) => <strong>{text}</strong> }}
//   />
//
// `params` are plain text placeholders (and the `count` that picks a plural
// form). `values` hold the markup: a function wraps the text of a
// <name>…</name> tag, a node replaces a {name} placeholder. Tags do not
// nest. The whole sentence stays one message, so a language can put the parts
// in any order.
export function Trans({ k, params, values = {} }: { k: MessageKey; params?: Params; values?: Values }) {
    const parts = fill(template(k, params), params).split(/(<\w+>.*?<\/\w+>|\{\w+\})/s);
    return (
        <>
            {parts.map((part, i) => {
                const tag = /^<(\w+)>(.*)<\/\1>$/s.exec(part);
                if (tag) {
                    const wrap = values[tag[1] ?? ''];
                    return <Fragment key={i}>{typeof wrap === 'function' ? wrap(tag[2]) : part}</Fragment>;
                }
                const name = /^\{(\w+)\}$/.exec(part)?.[1];
                const node = name === undefined ? undefined : values[name];
                return <Fragment key={i}>{node !== undefined && typeof node !== 'function' ? node : part}</Fragment>;
            })}
        </>
    );
}
