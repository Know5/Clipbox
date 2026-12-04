# 公开性能数据

本目录只保存通过 `scripts/export-performance.ps1` 导出的合成数据指标。

- [windows-0.5.3.json](windows-0.5.3.json)：2026-12-04 本机原生版验收，100 次图片/设置切换、OCR、60 秒空闲采样。
- [测试环境、指标定义与限制](../docs/PERFORMANCE.md)。

`raw/` 与 `build/native-acceptance/` 是本地忽略目录，原始报告可能含机器路径和运行时标识，不应提交。公开报告不含用户历史、正文、路径、进程 ID 或窗口句柄。采样值必须保留其版本与测量范围。
