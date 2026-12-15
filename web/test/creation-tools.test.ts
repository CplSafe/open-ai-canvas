import { expect, test } from "bun:test";
import { createInstance } from "i18next";
import { zhCN } from "../src/i18n/messages/zh-CN";
import { creationToolEntries, parseCreationTool } from "../src/lib/creation-tools";

test("creation tools expose the same localized shortcuts for the sidebar and palette", async () => {
    const i18n = createInstance();
    await i18n.init({ lng: "zh-CN", resources: { "zh-CN": { translation: zhCN } } });
    const entries = creationToolEntries(i18n.t);
    expect(entries.map(({ title }) => title)).toEqual(["视频创作", "图片创作", "文本创作", "音频创作", "Agent 对话", "爆款复刻"]);
    expect(entries.map(({ collapsedTitle }) => collapsedTitle)).toEqual(["视频", "图片", "文本", "音频", "对话", "复刻"]);
    expect(entries.map(({ to }) => to)).toEqual(["/create?tool=video", "/create?tool=image", "/create?tool=text", "/create/audio", "/create?tool=agent", "/create?tool=remake"]);
    for (const { id, to } of entries) {
        const url = new URL(to, "https://example.org");
        const slug = url.pathname === "/create/audio" ? "audio" : url.searchParams.get("tool");
        expect(id).toBe(`create-${parseCreationTool(slug)}`);
    }
});

test("empty or unrecognized tools do not select a creation mode", () => {
    for (const value of [null, "", "image/edit", "unknown", "__proto__", "constructor"]) expect(parseCreationTool(value)).toBeNull();
});
