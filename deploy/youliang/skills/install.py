"""Install the Youliang recipes with the native skill and curation APIs."""
import argparse
import http.cookiejar
import json
from pathlib import Path
import urllib.request
import urllib.error
import uuid

flows = {
    "Seedream": "用 Seedream 5.5 生成一张预览图，涉及改图时将底图排在第一张，标明每张参考图的作用。",
    "Seedance": "用 Seedance 2.0 Mini 做短样片。列出起始画面、主体动作、运镜和结束状态。核对时长、尺寸与声音支持情况，参考帧不足时不强行延展。",
    "双模型": "先用 Seedream 5.5 出关键帧，用户确认后才将已验收的节点交给 Seedance 2.0 Mini。分开报价，逐镜确认，不默认批量生成。",
}


def recipes():
    rows = Path(__file__).with_name("catalog.txt").read_text().splitlines()
    assert len(rows) == 60
    for idx, row in enumerate(rows, 1):
        no, group, name, mode, inputs, steps = row.split("|")
        assert int(no) == idx and inputs and steps
        description = f"{group} · {mode}｜准备{inputs}。{steps}"
        content = f"""---
name: youliang-{no}
description: {json.dumps(description, ensure_ascii=False)}
---
# {name}
## 素材确认
需要{inputs}。先核对用户选中的画布节点与已给信息，只询问影响制作的缺项，不重复提问。使用真实人物或品牌须确认授权。只用站内素材和已配置模型，不调用外部站点、脚本或发布服务。
## 制作与验收
{steps}
## 画布执行
{flows[mode]}
只要方案时直接交付可复制的提示词、素材顺序和检查清单。明确要求生成时，先读取画布，用 model_list 按实际素材和任务类型查询可用能力，使用返回的 selection，不猜测模型 ID 或渠道。说明本次改动和保留项，通过 generate_media 走系统报价与授权流程。缺能力时解释限制，不擅自更换模型。用 task_get 检查已提交任务，完成后回读结果节点并按上述标准逐项核对。未能查看的细节注明待人工确认，失败时说明原因，禁止自动重复扣费。
"""
        yield group, name, description, content


def install(origin, credentials, limit):
    client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def api(path, payload=None, method=None, upload=None):
        headers = {"Origin": origin, "Content-Type": "application/json"}
        body = json.dumps(payload).encode() if payload is not None else None
        if upload:
            boundary = uuid.uuid4().hex
            headers["Content-Type"] = "multipart/form-data; boundary=" + boundary
            parts = [f'--{boundary}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n' for k, v in upload.items() if k != "file"]
            parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="SKILL.md"\r\nContent-Type: text/markdown\r\n\r\n{upload["file"]}\r\n--{boundary}--\r\n')
            body = "".join(parts).encode()
        req = urllib.request.Request(origin + "/api/" + path, body, headers, method=method)
        try:
            with client.open(req, timeout=30) as response:
                return json.load(response)["data"]
        except urllib.error.HTTPError as exc:
            raise RuntimeError(path, exc.code, json.load(exc).get("msg")) from None

    api("auth/login", json.loads(credentials.read_text()))
    state = api("admin/skill-curation")

    def change(**patch):
        nonlocal state
        state = api("admin/skill-curation", dict(expectedRevision=state["revision"], **patch), "PUT")

    root_name = "商用技能"
    if not any(r["name"] == root_name for r in state["roots"]):
        change(root=dict(name=root_name, iconKey="palette", enabled=True, sortOrder=1))
    root = next(r["id"] for r in state["roots"] if r["name"] == root_name)
    skills = {}
    page = 1
    while True:
        data = api(f"skills?page={page}&pageSize=100")
        for item in data["skills"]:
            skills[item["skillName"]] = item
        if not data["hasMore"]:
            break
        page += 1
    for group, name, description, content in list(recipes())[:limit]:
        if not any(c["rootTag"] == root and c["name"] == group for c in state["categories"]):
            change(category=dict(rootTag=root, name=group, enabled=True, sortOrder=len(state["categories"])+1))
        category = next(c["id"] for c in state["categories"] if c["rootTag"] == root and c["name"] == group)
        if name not in skills:
            skills[name] = api("skills/install", upload=dict(name=name, description=description, tag="creative", isPrivate="false", file=content))["skill"]
        skill = skills[name]
        if skill["description"] != description or not skill["isOwner"]:
            raise ValueError(f"Conflicting skill: {name}")
        sid = skill["skillId"]
        if not any(a["skillId"] == sid and a["categoryId"] == category for a in state["assignments"]):
            change(assignment=dict(skillId=sid, rootId=root, categoryIds=[category]))
        print(group, name, sid, flush=True)
    if not state["enabled"]:
        change(enabled=True)
    print("Indexed:", api("skills?platformRootId="+root)["totalCount"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--credentials", type=Path, required=True)
    parser.add_argument("--limit", type=int, default=60, choices=range(1,61))
    args = parser.parse_args()
    install("https://ai.youliangengine.com", args.credentials, args.limit)
