import { Alert, App, Button, Form, InputNumber, Spin, Switch } from "antd";
import { Calculator, ExternalLink } from "lucide-react";
import { useEffect, useState } from "react";

import { getAdminArkPricing, saveAdminArkPricing, type ArkPricingInput, type ArkPricingSettings } from "@/services/api/ark-pricing";
import { ApiError } from "@/services/api/request";
import { AdminStatusBadge } from "../components/admin-ui";
import { AdminModal } from "../ui/overlays";

type Rates = Omit<ArkPricingInput, "revision">;
type RateField = "yuanPerCredit" | "multiplier";
const limits = {
    yuanPerCredit: { min: 0.0001, decimals: 6 },
    multiplier: { min: 0.01, decimals: 4 },
};

export function validArkRate(field: RateField, value: number | null | undefined): value is number {
    const { min, decimals } = limits[field];
    return typeof value === "number" && value >= min && value <= 100 && Number(value.toFixed(decimals)) === value;
}

function rateRule(field: RateField) {
    const { min, decimals } = limits[field];
    return {
        validator: async (_: unknown, value: number | null) => {
            if (!validArkRate(field, value)) throw new Error(`请输入 ${min} 至 100 之间的数，最多 ${decimals} 位小数`);
        },
    };
}

function ArkPricingPreview({ yuanPerCredit, multiplier }: Partial<Rates>) {
    const valid = validArkRate("yuanPerCredit", yuanPerCredit) && validArkRate("multiplier", multiplier);
    return (
        <div aria-live="polite" className="rounded-lg bg-foreground/5 p-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span>每 1 元官价对应的基础售价</span>
                <strong className="text-lg tabular-nums">{valid ? `${(multiplier / yuanPerCredit).toLocaleString("zh-CN", { maximumFractionDigits: 6 })} 积分` : "待填写"}</strong>
            </div>
            <p className="mt-1 text-xs text-foreground/60">官价 × 售价倍率 ÷ 积分单价，实际扣费还会计入用量和用户分组倍率。</p>
        </div>
    );
}

export function ArkPricingAction({ onSaved }: { onSaved: () => Promise<void> }) {
    const [open, setOpen] = useState(false);
    return (
        <>
            <Button icon={<Calculator className="size-4" />} onClick={() => setOpen(true)}>
                火山计费
            </Button>
            {open && <ArkPricingDialog onClose={() => setOpen(false)} onSaved={onSaved} />}
        </>
    );
}

function ArkPricingDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => Promise<void> }) {
    const { message } = App.useApp();
    const [form] = Form.useForm<Rates>();
    const [settings, setSettings] = useState<ArkPricingSettings>();
    const [retry, setRetry] = useState(0);
    const [error, setError] = useState("");
    const [saving, setSaving] = useState(false);
    const enabled = Form.useWatch("enabled", form);
    const yuanPerCredit = Form.useWatch("yuanPerCredit", form);
    const multiplier = Form.useWatch("multiplier", form);

    useEffect(() => {
        const controller = new AbortController();
        void getAdminArkPricing(controller.signal)
            .then((result) => {
                if (!controller.signal.aborted) setSettings(result);
            })
            .catch((cause) => {
                if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "读取火山计费设置失败");
            });
        return () => controller.abort();
    }, [retry]);

    const save = async (rates: Rates) => {
        if (!settings || saving || error) return;
        setSaving(true);
        let saved: ArkPricingSettings;
        try {
            const { enabled, yuanPerCredit, multiplier } = rates;
            saved = await saveAdminArkPricing({ enabled, yuanPerCredit, multiplier, revision: settings.revision });
        } catch (cause) {
            if (cause instanceof ApiError && (cause.status === 409 || cause.code === 409)) {
                setError("计费设置已变更，请重新加载后核对价格。");
            } else {
                message.error(cause instanceof Error ? cause.message : "保存火山计费设置失败");
            }
            setSaving(false);
            return;
        }
        try {
            await onSaved();
            if (saved.enabled && !saved.models.some((item) => item.managed)) {
                message.warning("设置已保存，当前没有可自动计费的模型。请核对渠道和手动价格。");
            } else {
                message.success("火山计费设置已保存");
            }
        } catch {
            message.warning("计费设置已保存，请刷新页面查看最新价格。");
        }
        onClose();
    };

    return (
        <AdminModal
            open
            title="火山方舟图片与视频计费"
            width={620}
            closable={!saving}
            keyboard={!saving}
            mask={{ closable: !saving }}
            okText="保存计费设置"
            okButtonProps={{ disabled: !settings || Boolean(error) }}
            confirmLoading={saving}
            onOk={() => form.submit()}
            cancelText="取消"
            cancelButtonProps={{ disabled: saving }}
            onCancel={onClose}
        >
            {error ? (
                <Alert
                    type="warning"
                    showIcon
                    title={error}
                    action={
                        <Button
                            size="small"
                            onClick={() => {
                                setSettings(undefined);
                                setError("");
                                setRetry((value) => value + 1);
                            }}
                        >
                            重新加载
                        </Button>
                    }
                />
            ) : !settings ? (
                <div role="status" className="flex justify-center gap-2 py-8">
                    <Spin size="small" />
                    读取计费设置
                </div>
            ) : (
                <Form form={form} layout="vertical" disabled={saving} requiredMark={false} initialValues={settings} clearOnDestroy onFinish={save}>
                    <div className="mb-4 flex items-center justify-between gap-4">
                        <div>
                            <strong>按官价自动换算积分</strong>
                            <p className="mt-1 text-xs text-foreground/60">仅对默认零价规格启用，保留手动定价。修改只影响新任务。</p>
                        </div>
                        <Form.Item noStyle name="enabled" valuePropName="checked">
                            <Switch aria-label="按官价自动换算积分" />
                        </Form.Item>
                    </div>
                    <div className="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
                        <Form.Item name="yuanPerCredit" label="1 积分等于多少钱" rules={[rateRule("yuanPerCredit")]}>
                            <InputNumber className="w-full" step={0.001} suffix="元" inputMode="decimal" placeholder="0.01" />
                        </Form.Item>
                        <Form.Item name="multiplier" label="售价倍率" rules={[rateRule("multiplier")]}>
                            <InputNumber className="w-full" step={0.1} suffix="倍" inputMode="decimal" placeholder="1" />
                        </Form.Item>
                    </div>
                    {(enabled ?? settings.enabled) ? <ArkPricingPreview yuanPerCredit={yuanPerCredit} multiplier={multiplier} /> : <Alert type="warning" showIcon title="关闭后，自动计费的模型将恢复启用前的价格，可能为 0 积分。" />}
                    <div className="mt-5 mb-2 flex flex-wrap items-center justify-between gap-2">
                        <strong>已保存的计费状态</strong>
                        <a className="inline-flex items-center gap-1" href="https://console.volcengine.com/ark/region%3Acn-beijing/docs/model-pricing" target="_blank" rel="noopener noreferrer">
                            查看火山方舟官价
                            <ExternalLink className="size-3.5" />
                        </a>
                    </div>
                    {settings.models.length ? (
                        settings.models.map((item, index) => (
                            <div key={`${item.model}-${index}`} className="flex items-start justify-between gap-3 border-t border-foreground/10 py-3">
                                <div className="min-w-0">
                                    <div className="break-all">{item.model}</div>
                                    <p className="mt-1 text-xs leading-relaxed whitespace-pre-line text-foreground/60">{item.priceSummary}</p>
                                </div>
                                <span className="shrink-0">
                                    <AdminStatusBadge label={item.managed ? "自动计费" : "沿用原价"} tone={item.managed ? "success" : "neutral"} />
                                </span>
                            </div>
                        ))
                    ) : (
                        <p className="text-foreground/60">暂无支持自动计费的火山图片或视频模型。</p>
                    )}
                </Form>
            )}
        </AdminModal>
    );
}
