import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { AudioSettingsPanel } from "../src/components/audio-settings-panel";
import { audioFormatOptionsForConfig, audioVoiceOptionsForConfig, canvasAudioSource, normalizeAudioFormatForConfig, normalizeAudioVoiceForConfig } from "../src/lib/audio-generation";
import { canvasThemes } from "../src/lib/canvas-theme";
import { CreationModeCard } from "../src/pages/create/creation-workspace";
import { createModelChannel, defaultConfig } from "../src/stores/use-config-store";

const model = "doubao-seed-audio-1-5-261128";
const channel = createModelChannel({
    id: "ark",
    scope: "system",
    models: [model],
    modelCosts: [{ model, capability: "audio", protocol: "volcengine-ark-audio", billingMode: "fixed_request", unitPriceMicrocredits: 0 }],
});
const config = { ...defaultConfig, model: "ark::" + model, audioModel: "ark::" + model, channels: [channel], audioVoice: "alloy", audioMode: "tts" };

describe("音频创作", () => {
    test("在创作页直接切换到音频模式", () => {
        const html = renderToStaticMarkup(
            <CreationModeCard mode="audio" agentActive={false} onModeChange={() => {}} onAgentSelect={() => {}}>
                音频编辑
            </CreationModeCard>,
        );
        expect(html).toContain('data-mode="audio" aria-pressed="true"');
        expect(html).toContain('aria-label="音频生成"');
        expect(html).toContain('data-mode="image" aria-pressed="false"');
        expect(html).toContain('data-mode="agent"');
    });

    test("方舟模型不沿用其他供应商的音色、输出格式或语音指令", () => {
        expect(audioVoiceOptionsForConfig(config)).toEqual([]);
        expect(normalizeAudioVoiceForConfig(config, "alloy")).toBe("");
        expect(audioFormatOptionsForConfig(config).map((entry) => entry.value)).toEqual(["mp3", "wav", "ogg_opus", "pcm"]);
        expect(normalizeAudioFormatForConfig(config, "flac")).toBe("mp3");
        expect(canvasAudioSource(config, []).mode).toBe("tts");
        expect(canvasAudioSource(config, ["音频1"]).mode).toBe("unified_edit");
        for (const referenceAudioLabels of [[], ["音频1"]]) {
            const html = renderToStaticMarkup(<AudioSettingsPanel config={config} referenceAudioLabels={referenceAudioLabels} theme={Object.values(canvasThemes)[0]} onConfigChange={() => {}} />);
            expect(html).not.toContain("Alloy");
            expect(html).not.toContain("渠道音色 ID");
            expect(html).not.toContain("声音指令");
            expect(html).not.toContain("音频生成模式");
            expect(html).toContain("自定义语速");
            expect(html).toContain("音频格式");
        }
    });
});
