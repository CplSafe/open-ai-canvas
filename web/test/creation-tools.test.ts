import { expect, test } from "bun:test";
import { createInstance } from "i18next";
import { zhCN } from "../src/i18n/messages/zh-CN";
import { creationToolEntries, parseCreationTool } from "../src/lib/creation-tools";
import { creationFileAccepted, creationUploadAccept } from "../src/pages/create/creation-assets";
import { creationLibraryDisabledReason } from "../src/pages/create/creation-library";
import { normalizeCreationComposerPreferences } from "../src/stores/use-creation-preferences-store";

test("creation tools expose the same localized shortcuts for the sidebar and palette", async () => {
    const i18n = createInstance();
    await i18n.init({ lng: "zh-CN", resources: { "zh-CN": { translation: zhCN } } });
    const entries = creationToolEntries(i18n.t);
    expect(entries.map(({ title }) => title)).toEqual(["视频创作", "图片创作", "文本创作", "音频创作", "Agent 对话", "爆款复刻"]);
    expect(entries.map(({ collapsedTitle }) => collapsedTitle)).toEqual(["视频", "图片", "文本", "音频", "对话", "复刻"]);
    expect(entries.map(({ to }) => to)).toEqual(["/create?tool=video", "/create?tool=image", "/create?tool=text", "/create?tool=audio", "/create?tool=agent", "/create?tool=remake"]);
    for (const { id, to } of entries) {
        const url = new URL(to, "https://example.org");
        const slug = url.searchParams.get("tool");
        expect(id).toBe(`create-${parseCreationTool(slug)}`);
    }
});

test("empty or unrecognized tools do not select a creation mode", () => {
    for (const value of [null, "", "image/edit", "unknown", "__proto__", "constructor"]) expect(parseCreationTool(value)).toBeNull();
});

test("音频模式恢复偏好并根据模型能力只接收参考音频", () => {
    expect(normalizeCreationComposerPreferences({ mode: "audio" }).mode).toBe("audio");
    expect(creationUploadAccept("audio")).toBe("audio/*");
    const limits = { maxImages: 0, maxVideos: 0, maxAudios: 3 };
    expect(creationFileAccepted("audio", { name: "声音.mp3", type: "audio/mpeg" })).toBe(true);
    expect(creationLibraryDisabledReason("audio", "audio", limits)).toBeUndefined();
    expect(creationLibraryDisabledReason("audio", "audio", { ...limits, maxAudios: 0 })).toBeTruthy();
    for (const kind of ["image", "video"]) {
        expect(creationFileAccepted("audio", { name: kind, type: kind + "/example" })).toBe(false);
        expect(creationLibraryDisabledReason("audio", kind, limits)).toBeTruthy();
    }
});
