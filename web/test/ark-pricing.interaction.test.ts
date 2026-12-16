import { expect, test } from "bun:test";
import { resolve } from "node:path";

test("火山计费的换算、校验、冲突重载与保存", () => {
    const result = Bun.spawnSync([process.execPath, "test", "./test/fixtures/ark-pricing.harness.tsx"], { cwd: resolve(import.meta.dir, ".."), timeout: 30000 });
    const output = new TextDecoder().decode(result.stdout) + new TextDecoder().decode(result.stderr);
    expect(result.exitCode, output).toBe(0);
    expect(output).toContain("0 fail");
}, 35000);
