import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// 微信小程序构建产物只打包 miniprogramRoot（miniprogram/）内的文件，
// 无法直接 import 目录外的 frontend/shared；这里把共享的 proto 生成客户端同步到
// miniprogram/shared/services，保持与 frontend/shared/services 完全一致。
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const sharedDir = join(root, "..", "shared", "services");
const targetRoot = join(root, "miniprogram", "shared", "services");

const FILES = [
  ["miniapp/v1/index.ts", "miniapp/v1/index.ts"],
  ["admin/v1/index.ts", "admin/v1/index.ts"],
];

for (const [source, target] of FILES) {
  const sourcePath = join(sharedDir, source);
  const targetPath = join(targetRoot, target);
  const content = readFileSync(sourcePath, "utf8");
  let previous = "";
  try {
    previous = readFileSync(targetPath, "utf8");
  } catch {
    // 首次同步时目标文件不存在，直接写入。
  }
  if (previous === content) {
    continue;
  }
  mkdirSync(dirname(targetPath), { recursive: true });
  writeFileSync(targetPath, content, "utf8");
  console.log(`[sync-shared-client] 已同步 ${source}`);
}
