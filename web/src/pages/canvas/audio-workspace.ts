import { nanoid } from "nanoid";
import type { CanvasLibrarySummary } from "@/services/api/user-data";

export const audioWorkspaceTitle = "音频创作";
const prefix = "audio-";

// 同名普通画布不参与自动打开。重命名或加入短剧项目后原画布归用户单独管理。
export function isAudioWorkspace(project: Pick<CanvasLibrarySummary, "id" | "title" | "projectId">) {
    return project.id.startsWith(prefix) && !project.projectId && project.title === audioWorkspaceTitle;
}

export function audioWorkspaceId() {
    return prefix + nanoid();
}

// 音频画布打开时播放器和下方的输入面板同时显示。给面板预留约 300px，
// 小窗口优先给节点及其上方工具条保留空间，避免播放键被面板挡住。
export function audioWorkspaceFocusY(height: number) {
    const composerSpace = Math.min(300, Math.max(0, height - 340));
    return (height - composerSpace) / 2;
}
