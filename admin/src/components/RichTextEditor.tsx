import { EditorContent, useEditor, useEditorState, type Editor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import {
    Bold,
    Code,
    Heading2,
    Heading3,
    ImagePlus,
    Italic,
    Link2,
    List,
    ListOrdered,
    Minus,
    Quote,
    Redo2,
    SquareCode,
    Strikethrough,
    Underline,
    Undo2,
    type LucideIcon,
} from 'lucide-react';
import { usePage } from '@inertiajs/react';
import { useEffect, useId, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';

import { LinkInput, asLink } from '@/components/LinkInput';
import { MediaPickerDialog } from '@/components/Media';
import { ImageNode } from '@/components/RichTextImage';
import { inputClass } from '@/components/ui';
import { t, type MessageKey } from '@/lib/i18n';
import { cspNonce } from '@/lib/nonce';
import { useRovingFocus } from '@/lib/roving';
import type { DocumentProps, FieldMeta, LinkKind, LinkValue, MediaItem, MediaLimits, RichText, Value } from '@/types';

// What the image button may do, for a field that allows images: the
// library's file types and whether the user may upload.
// uploadFolder is the field's upload folder's path (ADR 0044).
export type ImageLibrary = MediaLimits & { canUpload: boolean; uploadFolder?: string };

// safeURL mirrors richtext.SafeURL in Go: web, mail and phone links, or a
// path or fragment on the same site. The server checks again.
export function safeURL(href: string): boolean {
    if ((href.startsWith('/') && !href.startsWith('//')) || href.startsWith('#')) {
        return true;
    }
    try {
        const u = new URL(href);
        if (u.protocol === 'http:' || u.protocol === 'https:') {
            return u.host !== '';
        }
        if (u.protocol === 'mailto:' || u.protocol === 'tel:') {
            return u.pathname !== '';
        }
    } catch {
        return false;
    }
    return false;
}

const extensions = [
    StarterKit.configure({
        heading: { levels: [2, 3, 4] },
        // Pannier keeps documents as written; no empty paragraph is added at
        // the end.
        trailingNode: false,
        link: {
            openOnClick: false,
            autolink: true,
            defaultProtocol: 'https',
            HTMLAttributes: { target: null, rel: null },
            isAllowedUri: (url) => safeURL(url),
        },
    }),
    // Always there, so a document keeps its images in a field whose
    // schema no longer allows them; the server says what is wrong.
    ImageNode,
];

// RichTextEditor edits a document in Pannier's rich text format (see
// richtext/richtext.go). The editor's own JSON is close to the format; the
// server cleans it up on save.
export default function RichTextEditor({
    id,
    lang,
    dir,
    value,
    disabled,
    describedBy,
    invalid,
    label,
    images = null,
    onChange,
}: {
    id: string;
    // The language of the content (ADR 0036), not the admin's.
    lang?: string;
    dir?: 'ltr' | 'rtl';
    value: RichText | null;
    disabled: boolean;
    describedBy?: string;
    invalid?: boolean;
    label: string;
    // Set when the field allows images and the user may read the library.
    images?: ImageLibrary | null;
    onChange: (value: RichText | null) => void;
}) {
    const [picking, setPicking] = useState(false);
    // The JSON last sent to the form, so that a change from outside (a
    // discard) can be told apart from the editor's own.
    const sent = useRef(JSON.stringify(value));
    const editor = useEditor({
        extensions,
        content: value ?? '',
        editable: !disabled,
        // The editor's base styles are a <style> element, which the
        // admin's Content-Security-Policy allows only with its nonce.
        injectNonce: cspNonce,
        editorProps: {
            attributes: {
                id,
                role: 'textbox',
                'aria-multiline': 'true',
                'aria-label': label,
                ...(describedBy ? { 'aria-describedby': describedBy } : {}),
                ...(invalid ? { 'aria-invalid': 'true' } : {}),
                class: 'rich-text min-h-36 px-3 py-2.5 outline-none',
            },
        },
        onUpdate: ({ editor }) => {
            const next = editor.isEmpty ? null : (editor.getJSON() as RichText);
            sent.current = JSON.stringify(next);
            onChange(next);
        },
    });

    useEffect(() => {
        if (JSON.stringify(value) !== sent.current) {
            sent.current = JSON.stringify(value);
            editor.commands.setContent(value ?? '', { emitUpdate: false });
        }
    }, [editor, value]);

    useEffect(() => editor.setEditable(!disabled), [editor, disabled]);

    return (
        <div
            className={`${inputClass} !p-0 focus-within:ring-1 focus-within:ring-subtle key-focus-within:ring-2 key-focus-within:ring-accent ${invalid ? '!ring-danger' : ''} ${
                disabled ? 'bg-raised text-muted' : ''
            }`}
        >
            {!disabled && (
                <Toolbar editor={editor} editorId={id} onImage={images ? () => setPicking(true) : undefined} />
            )}
            {/* The content's language, not the toolbar's: the text inherits it. */}
            <div lang={lang} dir={dir}>
                <EditorContent editor={editor} />
            </div>
            {images && (
                <MediaPickerDialog
                    open={picking}
                    onClose={() => setPicking(false)}
                    onPick={(item: MediaItem) => {
                        setPicking(false);
                        editor
                            .chain()
                            .focus()
                            .insertContent({
                                type: 'image',
                                attrs: { media: item.id, alt: null, caption: null, file: item },
                            })
                            .run();
                    }}
                    label={t('rte.image')}
                    accept={['image/*']}
                    typeFilter="image/"
                    libraryTypes={images.types}
                    canUpload={images.canUpload}
                    uploadFolder={images.uploadFolder}
                    selected=""
                />
            )}
        </div>
    );
}

interface Tool {
    // The message key of the tool's name.
    label: MessageKey;
    icon: LucideIcon;
    keys?: string;
    active?: (e: Editor) => boolean;
    run: (e: Editor) => void;
}

const groups: Tool[][] = [
    [
        {
            label: 'rte.bold',
            icon: Bold,
            keys: '⌘B',
            active: (e) => e.isActive('bold'),
            run: (e) => e.chain().focus().toggleBold().run(),
        },
        {
            label: 'rte.italic',
            icon: Italic,
            keys: '⌘I',
            active: (e) => e.isActive('italic'),
            run: (e) => e.chain().focus().toggleItalic().run(),
        },
        {
            label: 'rte.underline',
            icon: Underline,
            keys: '⌘U',
            active: (e) => e.isActive('underline'),
            run: (e) => e.chain().focus().toggleUnderline().run(),
        },
        {
            label: 'rte.strikethrough',
            icon: Strikethrough,
            active: (e) => e.isActive('strike'),
            run: (e) => e.chain().focus().toggleStrike().run(),
        },
        {
            label: 'rte.code',
            icon: Code,
            keys: '⌘E',
            active: (e) => e.isActive('code'),
            run: (e) => e.chain().focus().toggleCode().run(),
        },
    ],
    [
        {
            label: 'rte.heading',
            icon: Heading2,
            active: (e) => e.isActive('heading', { level: 2 }),
            run: (e) => e.chain().focus().toggleHeading({ level: 2 }).run(),
        },
        {
            label: 'rte.subheading',
            icon: Heading3,
            active: (e) => e.isActive('heading', { level: 3 }),
            run: (e) => e.chain().focus().toggleHeading({ level: 3 }).run(),
        },
        {
            label: 'rte.bulletedList',
            icon: List,
            active: (e) => e.isActive('bulletList'),
            run: (e) => e.chain().focus().toggleBulletList().run(),
        },
        {
            label: 'rte.numberedList',
            icon: ListOrdered,
            active: (e) => e.isActive('orderedList'),
            run: (e) => e.chain().focus().toggleOrderedList().run(),
        },
        {
            label: 'rte.quote',
            icon: Quote,
            active: (e) => e.isActive('blockquote'),
            run: (e) => e.chain().focus().toggleBlockquote().run(),
        },
        {
            label: 'rte.codeBlock',
            icon: SquareCode,
            active: (e) => e.isActive('codeBlock'),
            run: (e) => e.chain().focus().toggleCodeBlock().run(),
        },
        { label: 'rte.divider', icon: Minus, run: (e) => e.chain().focus().setHorizontalRule().run() },
    ],
];

function Toolbar({ editor, editorId, onImage }: { editor: Editor; editorId: string; onImage?: () => void }) {
    const state = useEditorState({
        editor,
        selector: ({ editor: e }) => ({
            active: groups.map((g) => g.map((tool) => tool.active?.(e) ?? false)),
            link: e.isActive('link'),
            href: (e.getAttributes('link').href as string | undefined) ?? '',
            undo: e.can().undo(),
            redo: e.can().redo(),
        }),
    });
    const [linking, setLinking] = useState(false);
    // One Tab stop; the arrow keys, Home and End move between the buttons.
    const roving = useRovingFocus<HTMLDivElement>();

    return (
        <div className="sticky top-0 z-10 rounded-t-md border-b border-line bg-surface/95 backdrop-blur">
            <div
                ref={roving.ref}
                role="toolbar"
                aria-label={t('rte.toolbar')}
                aria-controls={editorId}
                onKeyDown={roving.onKeyDown}
                onFocus={roving.onFocus}
                className="flex flex-wrap items-center gap-0.5 p-1"
            >
                {groups.map((group, g) => (
                    <div key={g} className="flex items-center gap-0.5 border-e border-line pe-1 last:border-0">
                        {group.map((tool, index) => (
                            <ToolButton
                                key={tool.label}
                                tool={tool}
                                active={state.active[g]?.[index] ?? false}
                                onClick={() => tool.run(editor)}
                            />
                        ))}
                        {g === 0 && (
                            <ToolButton
                                tool={{ label: 'rte.link', icon: Link2, keys: '⌘K', run: () => {} }}
                                active={state.link || linking}
                                onClick={() => setLinking(!linking)}
                            />
                        )}
                        {g === groups.length - 1 && onImage && (
                            <ToolButton
                                tool={{ label: 'rte.image', icon: ImagePlus, run: () => {} }}
                                onClick={onImage}
                            />
                        )}
                    </div>
                ))}
                <div className="ms-auto flex items-center gap-0.5">
                    <ToolButton
                        tool={{ label: 'rte.undo', icon: Undo2, keys: '⌘Z', run: () => {} }}
                        disabled={!state.undo}
                        onClick={() => editor.chain().focus().undo().run()}
                    />
                    <ToolButton
                        tool={{ label: 'rte.redo', icon: Redo2, keys: '⇧⌘Z', run: () => {} }}
                        disabled={!state.redo}
                        onClick={() => editor.chain().focus().redo().run()}
                    />
                </div>
            </div>
            {linking && <LinkForm editor={editor} href={state.href} onClose={() => setLinking(false)} />}
            <LinkShortcut editor={editor} onOpen={() => setLinking(true)} />
        </div>
    );
}

function ToolButton({
    tool,
    active = false,
    disabled = false,
    onClick,
}: {
    tool: Tool;
    active?: boolean;
    disabled?: boolean;
    onClick: () => void;
}) {
    const Icon = tool.icon;
    const label = t(tool.label);
    const title = tool.keys ? t('rte.withShortcut', { label, keys: tool.keys }) : label;
    return (
        <button
            type="button"
            aria-label={label}
            aria-pressed={tool.active || tool.label === 'rte.link' ? active : undefined}
            title={title}
            disabled={disabled}
            // Keep the editor's selection while clicking.
            onMouseDown={(e) => e.preventDefault()}
            onClick={onClick}
            className={`grid size-7 place-items-center rounded text-muted hover:bg-hover hover:text-fg disabled:pointer-events-none disabled:opacity-40 ${
                active ? 'bg-accent-soft text-accent-text hover:bg-accent-soft hover:text-accent-text' : ''
            }`}
        >
            <Icon className="size-4" aria-hidden />
        </button>
    );
}

// LinkShortcut opens the link form with ⌘K while the editor has focus, in
// place of the studio's search.
function LinkShortcut({ editor, onOpen }: { editor: Editor; onOpen: () => void }) {
    useEffect(() => {
        const dom = editor.view.dom;
        function onKeyDown(e: KeyboardEvent) {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
                e.preventDefault();
                e.stopPropagation();
                onOpen();
            }
        }
        dom.addEventListener('keydown', onKeyDown);
        return () => dom.removeEventListener('keydown', onKeyDown);
    }, [editor, onOpen]);
    return null;
}

// LinkForm adds, changes or removes the link on the selection. Where the
// site has pages or the user reads the library, it offers what a link field
// does (LinkInput): a page or record, found by search, an address, or a
// file. A rich text link stores its address, so a page link is written as
// the page's path at the time (a move adds a redirect, docs/trees.md).
function LinkForm({ editor, href, onClose }: { editor: Editor; href: string; onClose: () => void }) {
    const { document } = usePage<{ document?: DocumentProps }>().props;
    const targets = document?.linkTargets ?? [];
    const kinds: LinkKind[] = [
        ...(targets.length > 0 ? (['record'] as const) : []),
        'url',
        ...(document?.library?.canRead ? (['media'] as const) : []),
    ];
    const [value, setValue] = useState(href);
    const [link, setLink] = useState<LinkValue | null>(href ? { type: 'url', url: href } : null);
    const [error, setError] = useState('');
    const errorId = useId();
    const formId = useId();
    const picker = kinds.length > 1;
    // The picker takes the cursor when it opens: the chosen kind, as a
    // radio group does.
    const box = useRef<HTMLDivElement>(null);
    useEffect(() => {
        if (picker) {
            box.current?.querySelector<HTMLElement>('input[type=radio]:checked, input, button')?.focus();
        }
        // Once, when it opens.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    function done() {
        onClose();
        editor.commands.focus();
    }

    // The address the link gets, '' for none, or null when it cannot be
    // used (and why is said).
    function target(): string | null {
        if (!picker || link?.type === 'url') {
            let next = (picker ? (link?.url ?? '') : value).trim();
            if (/^[\w.-]+\.[a-z]{2,}(\/|$)/i.test(next)) {
                next = `https://${next}`;
            }
            if (next !== '' && !safeURL(next)) {
                setError(t('rte.linkInvalid'));
                return null;
            }
            return next;
        }
        if (!link?.id) {
            return '';
        }
        const url = link._url ?? '';
        if (url === '') {
            setError(t('rte.linkNoAddress'));
            return null;
        }
        if (link.type === 'media') {
            return url;
        }
        return sitePath(url) + (link.fragment ? `#${link.fragment}` : '');
    }

    function apply(e: { preventDefault(): void; stopPropagation(): void }) {
        e.preventDefault();
        e.stopPropagation();
        const next = target();
        if (next === null) {
            return;
        }
        if (next === '') {
            editor.chain().focus().extendMarkRange('link').unsetLink().run();
            onClose();
            return;
        }
        const chain = editor.chain().focus().extendMarkRange('link');
        if (editor.state.selection.empty && !editor.isActive('link')) {
            const text = link?.type === 'record' || link?.type === 'media' ? link._label || next : next;
            chain.insertContent({ type: 'text', text, marks: [{ type: 'link', attrs: { href: next } }] }).run();
        } else {
            chain.setLink({ href: next }).run();
        }
        onClose();
    }

    // Enter applies and Escape cancels, unless a control inside (the
    // record search) took the key: the editor sits inside the document's
    // form, which Enter would save.
    function onKeyDown(e: ReactKeyboardEvent) {
        if (e.defaultPrevented) {
            return;
        }
        if (e.key === 'Enter' && e.target instanceof HTMLInputElement) {
            apply(e);
        } else if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            done();
        }
    }

    const field = {
        name: `${formId}-link`,
        kind: 'link',
        label: t('rte.linkTarget'),
        help: '',
        required: false,
        private: false,
        options: null,
        linkKinds: kinds,
        targets,
    } as unknown as FieldMeta;

    return (
        // Not a <form>: the editor already sits inside the document's form.
        <div ref={box} onKeyDown={onKeyDown} className="flex flex-wrap items-start gap-2 border-t border-line p-2">
            <div className={picker ? 'min-w-0 basis-full' : 'min-w-0 flex-1'}>
                {picker ? (
                    <LinkInput
                        field={field}
                        value={link as unknown as Value}
                        values={{}}
                        options={[]}
                        disabled={false}
                        targetOnly
                        onChange={(next) => {
                            setLink(asLink(next));
                            setError('');
                        }}
                    />
                ) : (
                    <input
                        autoFocus
                        aria-label={t('rte.linkAddress')}
                        placeholder={t('rte.linkPlaceholder')}
                        value={value}
                        onChange={(e) => {
                            setValue(e.target.value);
                            setError('');
                        }}
                        aria-invalid={error ? true : undefined}
                        aria-describedby={error ? errorId : undefined}
                        className={`${inputClass} h-8 text-[13px]`}
                    />
                )}
                {/* Read out when it appears: focus stays where it is
                    (WCAG 3.3.1, 4.1.3). */}
                <p id={errorId} role="alert" className={error ? 'mt-1 text-[12px] text-danger' : 'sr-only'}>
                    {error}
                </p>
            </div>
            <button
                type="button"
                onClick={apply}
                className="h-8 rounded-md bg-accent px-3 text-[13px] font-medium text-accent-fg hover:bg-accent-hover"
            >
                {href ? t('rte.linkUpdate') : t('rte.linkAdd')}
            </button>
            {href && (
                <button
                    type="button"
                    onClick={() => {
                        editor.chain().focus().extendMarkRange('link').unsetLink().run();
                        onClose();
                    }}
                    className="h-8 rounded-md px-3 text-[13px] font-medium text-muted ring-1 ring-line-field hover:bg-hover hover:text-fg"
                >
                    {t('common.remove')}
                </button>
            )}
            <button
                type="button"
                onClick={done}
                className="h-8 rounded-md px-3 text-[13px] font-medium text-muted hover:bg-hover hover:text-fg"
            >
                {t('common.cancel')}
            </button>
        </div>
    );
}

// sitePath turns a page's address on the site into a path, so the link
// works wherever the site is served.
function sitePath(url: string): string {
    try {
        const u = new URL(url, window.location.href);
        return u.protocol === 'http:' || u.protocol === 'https:' ? `${u.pathname}${u.search}${u.hash}` : url;
    } catch {
        return url;
    }
}
