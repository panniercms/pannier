import {
    Award,
    BedDouble,
    BookOpen,
    Bookmark,
    Briefcase,
    Building2,
    CalendarDays,
    Camera,
    CircleHelp,
    ClipboardList,
    Clock,
    File,
    FileText,
    Files,
    Film,
    Folder,
    FolderKanban,
    Globe,
    GraduationCap,
    Heart,
    House,
    ImageIcon,
    Images,
    Languages,
    Layers,
    LayoutTemplate,
    Leaf,
    LibraryBig,
    Lightbulb,
    LinkIcon,
    ListTree,
    Mail,
    MapIcon,
    MapPin,
    Megaphone,
    MessageSquare,
    Mic,
    Music,
    Newspaper,
    Package,
    Palette,
    PenLine,
    Quote,
    Rocket,
    Scale,
    Settings,
    ShoppingBag,
    Signpost,
    SlidersHorizontal,
    Star,
    Store,
    Tag,
    Tags,
    Ticket,
    Trophy,
    UserRound,
    UsersRound,
    UtensilsCrossed,
    Video,
    type LucideIcon,
} from 'lucide-react';

// The line icon of a collection where the admin moves between collections:
// the navigation rail's list column, the drawer, the command palette, the
// editor's way back and Home (ADR 0022, notes of 2026-12-11).

// icons are the icons a collection may name in schema.Collection.Icon, by
// lucide's kebab-case names: exactly schema.Icons (schema/icon.go), which a
// Go test keeps in step with this object. Only these are imported, so the
// bundle carries no other lucide icon for collections. The list and what
// each is for are in docs/admin-layout.md#icons.
export const icons: Record<string, LucideIcon> = {
    newspaper: Newspaper,
    file: File,
    files: Files,
    'file-text': FileText,
    'book-open': BookOpen,
    'pen-line': PenLine,
    quote: Quote,
    megaphone: Megaphone,
    'message-square': MessageSquare,
    mail: Mail,
    bookmark: Bookmark,
    image: ImageIcon,
    images: Images,
    camera: Camera,
    video: Video,
    film: Film,
    music: Music,
    mic: Mic,
    'users-round': UsersRound,
    'user-round': UserRound,
    'building-2': Building2,
    briefcase: Briefcase,
    'graduation-cap': GraduationCap,
    award: Award,
    trophy: Trophy,
    tag: Tag,
    tags: Tags,
    folder: Folder,
    'folder-kanban': FolderKanban,
    layers: Layers,
    'library-big': LibraryBig,
    'list-tree': ListTree,
    'clipboard-list': ClipboardList,
    'layout-template': LayoutTemplate,
    signpost: Signpost,
    languages: Languages,
    'sliders-horizontal': SlidersHorizontal,
    settings: Settings,
    link: LinkIcon,
    globe: Globe,
    house: House,
    scale: Scale,
    'shopping-bag': ShoppingBag,
    package: Package,
    store: Store,
    ticket: Ticket,
    'calendar-days': CalendarDays,
    clock: Clock,
    'map-pin': MapPin,
    map: MapIcon,
    'bed-double': BedDouble,
    star: Star,
    heart: Heart,
    'circle-help': CircleHelp,
    lightbulb: Lightbulb,
    rocket: Rocket,
    'utensils-crossed': UtensilsCrossed,
    leaf: Leaf,
    palette: Palette,
};

// When the developer names no icon, the admin chooses one from the
// collection's name: the collections Pannier gives (menus, forms, redirects,
// strings) and the common kinds of a site (articles, pages, people,
// tags…). Anything else gets a page, or a stack of pages for a collection
// of many. Each rule is a word the name starts with, or holds after an
// underscore or a hyphen, in the order they are tried.
const rules: [RegExp, LucideIcon][] = [
    [/^(menu|navigation)/, ListTree],
    [/^(form|submission)/, ClipboardList],
    [/^redirect/, Signpost],
    [/^(string|translation)/, Languages],
    [/^(setting|config|option)/, SlidersHorizontal],
    [/^(article|post|news|blog|stor(y|ies)|journal|entr(y|ies))/, Newspaper],
    [/^(announcement|notice|alert|banner)/, Megaphone],
    [/^(page|landing)/, File],
    [/^(author|people|person|user|member|staff|team|speaker|contributor|writer)/, UsersRound],
    [/^(tag|label|keyword)/, Tag],
    [/^(categor|topic|section|collection|folder)/, Folder],
    [/^(product|shop|item)/, ShoppingBag],
    [/^(event|session|schedule)/, CalendarDays],
    [/^(faq|question)/, CircleHelp],
    [/^(testimonial|quote|review)/, Quote],
    [/^(gallery|galleries|photo|image|album)/, Images],
    [/^(job|career|vacanc)/, Briefcase],
    [/^(location|place|venue|store|office)/, MapPin],
    [/^(vendor|brand|compan|organi|partner|client|sponsor)/, Building2],
    [/^(project|case|work|portfolio)/, FolderKanban],
    [/^(doc|guide|chapter|book|recipe|lesson|course)/, BookOpen],
];

// collectionIcon returns the collection's icon: the one the developer
// named, when the admin has it, or else one chosen from its name.
export function collectionIcon(name: string, single = false, icon = ''): LucideIcon {
    const chosen = Object.hasOwn(icons, icon) ? icons[icon] : undefined;
    if (chosen) {
        return chosen;
    }
    const words = name.toLowerCase().split(/[_-]+/);
    for (const [rule, guess] of rules) {
        if (words.some((w) => rule.test(w))) {
            return guess;
        }
    }
    return single ? File : Files;
}
