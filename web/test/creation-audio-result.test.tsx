import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { reconcileCreationTaskMessages, type PersistedCreationTask } from "@/pages/create/creation-conversations";
import { buildConversationExportMarkdown } from "@/pages/create/creation-workspace-history";
import { CreationMessageView } from "@/pages/create/creation-workspace-messages";
import { creationResultEntries } from "@/pages/create/creation-result-urls";
import type { CreationMessage, CreationConversation } from "@/pages/create/creation-types";
import * as runtime from "@/pages/create/creation-runtime";

const createdAt = "2026-12-15T10:20:30.000Z";
const assistant: CreationMessage = {
    id: "audio-result",
    role: "assistant",
    mode: "audio",
    content: "",
    createdAt,
    status: "pending",
    settings: { audio: { audioFormat: "wav", audioMode: "unified_edit" }, ratio: "16:9", count: "4", seconds: "10", videoQuality: "1080p", quality: "2K" },
    taskIds: ["task-audio"],
};
const conversation: CreationConversation = { id: "thread", title: "开场白", updatedAt: createdAt, messages: [assistant] };
const noop = () => {};
function render(item: CreationMessage) {
    return renderToStaticMarkup(
        <CreationMessageView item={item} shotNumber={0} onRetryFailure={noop} onRefreshResult={noop} onRecoverMedia={noop} onCreateVariant={noop} onEditUserMessage={noop} onUseImageReference={noop} onContinueCanvas={noop} openingCanvas={false} />,
    );
}

describe("创作页音频消息", () => {
    test("历史加载仅使用稳定的资源标识，试听和下载时再签名", () => {
        const result = creationResultEntries({
            storageKeys: ["resource:audio-1"],
            storedUrls: ["https://cdn.example/expired.mp3?expires=1"],
            resolvedByKey: {},
            failedByKey: {},
            isVideo: false,
            resolveOnPlay: true,
            isRemoteKey: (key) => key.startsWith("resource:"),
        });
        expect(result).toEqual({ entries: [{ key: "resource:audio-1", url: "" }], resolving: false });
        const markup = render({ ...assistant, status: "done", resultStorageKeys: ["resource:audio-1"] });
        expect(markup).toContain("音频生成");
        expect(markup).toContain("试听进度");
        expect(markup).toContain("下载音频");
        expect(markup).toContain("WAV");
        expect(markup).toContain("生成同款");
        expect(markup).not.toContain("添加到画布");
        expect(markup).not.toContain("预览生成图片");
    });

    test("进度、失败与重连沿用创作卡片，提示音频参数", () => {
        const pending = render({ ...assistant, generationStatus: "running", generationStage: "调用生成模型" });
        expect(pending).toContain("正在生成音频");
        expect(pending).toContain("配音 · WAV");
        expect(pending).not.toContain("16:9");
        expect(render({ ...assistant, status: "error", errorKind: "sync" })).toContain("重新获取结果");
        expect(render({ ...assistant, status: "error", errorKind: "task" })).toContain("重新生成");
    });

    test("重连后的音频可以播放并以正确类型导出", () => {
        const task: PersistedCreationTask = { id: "task-audio", type: "canvas_audio", status: "succeeded", createdAt, updatedAt: createdAt, attempts: 1, prompt: "开场白", creationResultStorageKeys: ["resource:saved-audio"] };
        const [restored] = reconcileCreationTaskMessages(runtime, [conversation], [task]);
        expect(restored.messages[0]).toMatchObject({ status: "done", content: "音频已生成", resultStorageKeys: ["resource:saved-audio"] });
        expect(render(restored.messages[0])).toContain("下载音频");
        const markdown = buildConversationExportMarkdown(restored, "创作助手", "用户");
        expect(markdown).toContain("[音频生成]");
        expect(markdown).not.toContain("resource:");
    });
});
