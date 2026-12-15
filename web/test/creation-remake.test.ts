import { expect, test } from "bun:test";
import { remakeInputError, remakePrompt } from "../src/pages/create/creation-remake";

const video = { id: "v", name: "motion", type: "video/mp4", url: "blob:motion", previewUrl: "" };
const image = { id: "i", name: "subject", type: "image/jpeg", dataUrl: "data:image/jpeg;base64,a", previewUrl: "" };

test("remake requires one motion source and a subject before quoting a video", () => {
    expect(remakeInputError([])).toContain("原视频");
    expect(remakeInputError([video])).toContain("参考图");
    expect(remakeInputError([video, image, { ...video, id: "v2" }])).toContain("一段");
    expect(remakeInputError([image, video])).toBe("");
});
test("remake binds images by media order and preserves user direction", () => {
    const text = remakePrompt("背景改成海岸", [image, video, { ...image, id: "i2" }]);
    expect(text).toContain("@视频1");
    expect(text).toContain("@图片1");
    expect(text).toContain("@图片2");
    expect(text.endsWith("背景改成海岸")).toBe(true);
});
