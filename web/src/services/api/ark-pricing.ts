import { http } from "./request";

export type ArkPricingInput = {
    enabled: boolean;
    yuanPerCredit: number;
    multiplier: number;
    revision: number;
};

export type ArkPricingSettings = ArkPricingInput & {
    updatedAt?: string;
    models: { model: string; kind: "image" | "video"; managed: boolean; priceSummary: string }[];
};

export function getAdminArkPricing(signal?: AbortSignal) {
    return http.get<ArkPricingSettings>("/admin/ark-pricing", { signal });
}

export function saveAdminArkPricing(input: ArkPricingInput) {
    return http.put<ArkPricingSettings>("/admin/ark-pricing", input);
}
