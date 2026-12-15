import type { TFunction } from "i18next";
import { AudioLines, Clapperboard, Image, MessageSquareText, Repeat2, Type } from "lucide-react";

const tools = [
    { slug: "video", icon: Clapperboard },
    { slug: "image", icon: Image },
    { slug: "text", icon: Type },
    { slug: "audio", icon: AudioLines },
    { slug: "agent", icon: MessageSquareText },
    { slug: "remake", icon: Repeat2 },
] as const;

export type CreationTool = (typeof tools)[number]["slug"];

export function parseCreationTool(value: string | null): CreationTool | null {
    return tools.find((tool) => tool.slug === value)?.slug ?? null;
}

export function creationToolEntries(t: TFunction) {
    return tools.map(({ slug, icon }) => ({
        id: `create-${slug}`,
        icon,
        title: t(`nav.creationTools.${slug}`),
        collapsedTitle: t(`nav.collapsed.${slug}`),
        to: slug === "audio" ? "/create/audio" : `/create?tool=${slug}`,
    }));
}
