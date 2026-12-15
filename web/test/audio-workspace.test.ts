import { expect, test } from "bun:test";
import { audioWorkspaceId, audioWorkspaceTitle, isAudioWorkspace } from "../src/pages/canvas/audio-workspace";

test("音频入口仅恢复专用的独立画布，不复用同名画布、已改名画布或项目画布", () => {
    const audio = { id: audioWorkspaceId(), title: audioWorkspaceTitle };
    const ordinary = { ...audio, id: "other" };
    expect([ordinary, audio].find(isAudioWorkspace)).toBe(audio);
    expect(isAudioWorkspace({ ...audio, title: "配乐初稿" })).toBe(false);
    expect(isAudioWorkspace({ ...audio, projectId: "drama-1" })).toBe(false);
    expect(audioWorkspaceId()).not.toBe(audio.id);
});
