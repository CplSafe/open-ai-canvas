import { afterAll, expect, spyOn, test } from "bun:test";
import { Window } from "happy-dom";

// This harness runs in a separate Bun process so the DOM stays isolated from server rendering tests.
const dom = new Window({ url: "http://localhost/admin/channels" });
for (const key of [
    "window",
    "document",
    "navigator",
    "HTMLBodyElement",
    "HTMLHtmlElement",
    "HTMLElement",
    "HTMLAnchorElement",
    "HTMLInputElement",
    "HTMLTextAreaElement",
    "Element",
    "SVGElement",
    "ShadowRoot",
    "Node",
    "CustomEvent",
    "MutationObserver",
    "ResizeObserver",
    "getComputedStyle",
    "requestAnimationFrame",
    "cancelAnimationFrame",
]) {
    const raw = key === "window" ? dom : dom[key as keyof Window];
    const value = ["getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame"].includes(key) ? (raw as Function).bind(dom) : raw;
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
}
Object.defineProperty(globalThis, "IS_REACT_ACT_ENVIRONMENT", { configurable: true, writable: true, value: true });
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { App, ConfigProvider } = await import("antd");
const { ArkPricingAction, validArkRate } = await import("../../src/pages/admin/channels/ark-pricing-dialog");
const { http, ApiError } = await import("../../src/services/api/request");
afterAll(() => dom.happyDOM.abort());

test("计费输入拒绝越界、超精度和空值", () => {
    for (const value of [0.0001, 0.123456, 100]) expect(validArkRate("yuanPerCredit", value)).toBe(true);
    for (const value of [0.01, 1.5555, 100]) expect(validArkRate("multiplier", value)).toBe(true);
    for (const value of [null, undefined, 0, 0.00001, -1, Infinity, NaN, 101, 0.1234567]) expect(validArkRate("yuanPerCredit", value)).toBe(false);
    for (const value of [0.001, 1.00001, 100.01]) expect(validArkRate("multiplier", value)).toBe(false);
});

async function click(label: string) {
    const button = Array.from(document.querySelectorAll("button")).find((item) => item.textContent?.replace(/\s/g, "") === label);
    expect(button).toBeTruthy();
    await act(async () => button!.click());
}

async function input(name: string, value: string) {
    const field = document.querySelector(`input[id="${name}"]`)!;
    await act(async () => {
        Object.getOwnPropertyDescriptor(dom.HTMLInputElement.prototype, "value")!.set!.call(field, value);
        field.dispatchEvent(new dom.Event("input", { bubbles: true }) as unknown as Event);
    });
}

test("保存只上传费率和版本，冲突时用户重新加载并核对新费率", async () => {
    const settings = { enabled: true, revision: 3, yuanPerCredit: 0.01, multiplier: 1, models: [{ model: "Seedream", kind: "image", managed: true, priceSummary: "按张计费" }] };
    const get = spyOn(http, "get")
        .mockResolvedValueOnce(settings)
        .mockResolvedValue({ ...settings, revision: 4, multiplier: 2 });
    const put = spyOn(http, "put")
        .mockRejectedValueOnce(new ApiError("conflict", { status: 409 }))
        .mockResolvedValue(settings);
    let refreshes = 0;
    const root = createRoot(document.body.appendChild(document.createElement("div")));
    try {
        await act(async () =>
            root.render(
                <ConfigProvider theme={{ token: { motion: false } }}>
                    <App>
                        <ArkPricingAction
                            onSaved={async () => {
                                refreshes++;
                            }}
                        />
                    </App>
                </ConfigProvider>,
            ),
        );
        expect(get).not.toHaveBeenCalled();
        await click("火山计费");
        expect(get.mock.calls[0]?.[0]).toBe("/admin/ark-pricing");
        expect(document.body.textContent).toContain("按张计费");
        expect(document.body.textContent).toContain("100 积分");
        await input("multiplier", "1.25");
        expect(document.body.textContent).toContain("125 积分");
        await input("yuanPerCredit", "0");
        await click("保存计费设置");
        expect(put).not.toHaveBeenCalled();
        await input("yuanPerCredit", "0.05");
        expect(document.body.textContent).toContain("25 积分");
        await click("保存计费设置");
        expect(put.mock.calls[0]).toEqual(["/admin/ark-pricing", { enabled: true, revision: 3, yuanPerCredit: 0.05, multiplier: 1.25 }]);
        expect(refreshes).toBe(0);
        await click("重新加载");
        expect(document.body.textContent).toContain("200 积分");
        await act(async () => document.querySelector<HTMLButtonElement>('[role="switch"]')!.click());
        expect(document.body.textContent).toContain("恢复启用前的价格");
        await click("保存计费设置");
        expect(put.mock.calls[1]).toEqual(["/admin/ark-pricing", { enabled: false, revision: 4, yuanPerCredit: 0.01, multiplier: 2 }]);
        expect(refreshes).toBe(1);
    } finally {
        get.mockRestore();
        put.mockRestore();
        await act(async () => root.unmount());
    }
});
