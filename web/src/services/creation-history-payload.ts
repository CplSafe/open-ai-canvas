import type { CanvasAudioSettingKey } from "@/components/canvas/canvas-audio-settings-popover";
import type { CreationConversation, CreationMessage } from "@/pages/create/creation-types";
import type { HistoryDetail } from "./api/creation-history";

const messageFields =
    "id role mode content reasoning createdAt status model resultStorageKeys error generationErrorCode generationOperation attachments references settings taskIds clientOperationId retryOf attemptGroupId generationStage generationEffectKeys errorKind mediaRecoverable syncInterrupted".split(
        " ",
    );
const referenceFields = "id name type storageKey previewStorageKey bytes width height durationMs nodeId kind label title text active sourceType assetId category mentionToken attachmentId toolId toolType toolIcon".split(" ");
const audioFields = [
    "audioMode",
    "audioVoice",
    "audioFormat",
    "audioSpeed",
    "audioLanguage",
    "audioDialect",
    "audioInstructions",
    "audioEmotionControlMethod",
    "audioEmotionRandom",
    "audioEmotionHappy",
    "audioEmotionAngry",
    "audioEmotionSad",
    "audioEmotionAfraid",
    "audioEmotionDisgusted",
    "audioEmotionMelancholic",
    "audioEmotionSurprised",
    "audioEmotionCalm",
] as const satisfies readonly CanvasAudioSettingKey[];

// 只保留本机重试需要的参数。模型配置对象还包含渠道凭据，不可整体保存或还原。
export function creationAudioSettings(value: unknown): Partial<Record<CanvasAudioSettingKey, string>> {
    const audio: Partial<Record<CanvasAudioSettingKey, string>> = {};
    if (!value || typeof value !== "object" || Array.isArray(value)) return audio;
    const source = value as Record<string, unknown>;
    for (const key of audioFields) {
        const entry = source[key];
        if (Object.hasOwn(source, key) && typeof entry === "string") audio[key] = entry;
    }
    return audio;
}

function pick(value: Record<string, unknown>, keys: string[]) {
    return Object.fromEntries(keys.filter((key) => value[key] !== undefined).map((key) => [key, value[key]]));
}

// Compare the durable contract, never signed/display URLs or provider configuration snapshots.
export function historyMessagePayload(message: CreationMessage): Record<string, unknown> {
    const payload = pick(message as unknown as Record<string, unknown>, messageFields);
    for (const field of ["attachments", "references"] as const) {
        if (message[field]) payload[field] = message[field]!.map((item) => pick(item as unknown as Record<string, unknown>, referenceFields));
    }
    if (message.settings) payload.settings = pick(message.settings, ["ratio", "seconds", "quality", "videoQuality", "count"]);
    return payload;
}

export function historyFingerprint(value: unknown): string {
    if (Array.isArray(value)) return `[${value.map(historyFingerprint).join(",")}]`;
    if (value && typeof value === "object")
        return `{${Object.entries(value)
            .filter(([, v]) => v !== undefined)
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([k, v]) => `${JSON.stringify(k)}:${historyFingerprint(v)}`)
            .join(",")}}`;
    return JSON.stringify(value) ?? "null";
}

export function historyMetadata(conversation: Pick<CreationConversation, "title" | "canvasId">) {
    return { title: conversation.title, ...(conversation.canvasId ? { canvasId: conversation.canvasId } : {}) };
}

export function conversationFromHistory(detail: HistoryDetail): CreationConversation {
    return { id: detail.id, title: detail.title, updatedAt: detail.updatedAt, ...(detail.canvasId ? { canvasId: detail.canvasId } : {}), messages: detail.messages.filter((item) => !item.deleted).map((item) => item.data as CreationMessage) };
}
