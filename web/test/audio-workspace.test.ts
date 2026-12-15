import { expect, test } from "bun:test";
import { audioWorkspaceFocusY, audioWorkspaceId, audioWorkspaceTitle, isAudioWorkspace } from "../src/pages/canvas/audio-workspace";

test("音频入口仅恢复专用的独立画布，不复用同名画布、已改名画布或项目画布", () => {
    const audio = { id: audioWorkspaceId(), title: audioWorkspaceTitle };
    const ordinary = { ...audio, id: "other" };
    expect([ordinary, audio].find(isAudioWorkspace)).toBe(audio);
    expect(isAudioWorkspace({ ...audio, title: "配乐初稿" })).toBe(false);
    expect(isAudioWorkspace({ ...audio, projectId: "drama-1" })).toBe(false);
    expect(audioWorkspaceId()).not.toBe(audio.id);
});

test("音频入口在笔记本和手机上为播放器、工具条和输入面板留出空间", () => {
    for (const [height, panelHeight, bottom] of [
        [720, 282, 68],
        [844, 350, 12],
        [667, 350, 12],
    ]) {
        const y = audioWorkspaceFocusY(height);
        expect(y - 134).toBeGreaterThan(20);
        expect(y + 60 + 12).toBeLessThanOrEqual(height - panelHeight - bottom);
    }
    expect(audioWorkspaceFocusY(300)).toBe(150);
});
