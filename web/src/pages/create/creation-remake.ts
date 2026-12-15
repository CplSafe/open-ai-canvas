import { buildVideoRemakePrompt } from "@/lib/prompts/video-remake";
import { splitCreationAttachments, type CreationAttachment } from "./creation-assets";

export function remakeInputError(attachments: CreationAttachment[]) {
    const { referenceImages, referenceVideos } = splitCreationAttachments(attachments);
    if (referenceVideos.length !== 1) return "请选择一段原视频作为动作参考";
    if (!referenceImages.length) return "请添加一张或多张主体参考图";
    return "";
}

export function remakePrompt(prompt: string, attachments: CreationAttachment[]) {
    const { referenceImages } = splitCreationAttachments(attachments);
    const references = referenceImages.map((_, index) => ({ label: `@图片${index + 1}` }));
    return [buildVideoRemakePrompt(references, []), prompt].join("\n\n");
}
