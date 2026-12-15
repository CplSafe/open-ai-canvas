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
