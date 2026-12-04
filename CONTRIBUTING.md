# 开发与贡献

## 环境

- Windows 10/11 x64。
- Go 1.27.3 或更新版本，项目使用 `toolchain go1.27.4`。
- PowerShell 与 Git。无需 Node.js、前端打包工具或本地数据库服务。

```powershell
git clone https://github.com/Know5/Clipbox.git
cd Clipbox
go run .
```

应用通常读写当前用户的数据目录。开发实例需要独立数据时，显式传入其他目录；进程验收应使用项目提供的隔离脚本。

## 验证

```powershell
.\scripts\check-public-content.ps1
.\scripts\check-headless.ps1
```

基础检查包含完整 Go 回归与 `go vet`。测试通过副作用边界替换写剪贴板和注入粘贴，不修改用户历史或启动项。

验证 Windows 内置 OCR 时：

```powershell
.\scripts\check-headless.ps1 -WithOCR
```

运行独立进程验收时：

```powershell
.\scripts\check-native-performance.ps1 -Cycles 100 -IdleSeconds 60 -WithOCR
```

该脚本创建独立合成数据目录。若环境不能等待桌面合成，可加 `-NoCompositionWait`，但结果只能标为绘制完成时间。原始报告保留在被 Git 忽略的 `build/native-acceptance/`，不能直接加入仓库。

## 构建与打包

```powershell
.\scripts\build-native.ps1
.\scripts\package-release.ps1
```

构建脚本生成 `dist/native/ClipBox.exe` 与 `ClipBox-ocr.exe`，使用路径裁剪和固定 Windows 资源配置。打包脚本执行验证、通过显式文件清单生成 ZIP、SHA-256 文件与程序校验清单；`-SkipBuild` 仅用于已经验证的本地构建。

## 性能数据公开

先运行进程验收，再导出公开报告：

```powershell
.\scripts\export-performance.ps1 `
  -InputPath 'build/native-acceptance/<run-id>/performance.json' `
  -OutputPath 'performance/windows-0.5.3.json'
.\scripts\check-public-content.ps1
```

导出器只保留数值指标、通用环境描述和程序哈希，不复制完整运行时对象、查询内容、路径、PID 或窗口句柄。不要手动修改测试数值，也不要将不同构建或不同测量范围的数据混在一起。

## 提交约定

- 保持业务、平台与视图边界清晰；设计背景见[架构文档](ARCHITECTURE.md)。
- 修复可观察的问题，并为重要边界添加有意义的回归测试。
- 涉及捕获或粘贴时，检查顺序、取消、隐私过滤、连续复制和退出清理。
- 涉及性能时，说明版本、合成数据、采样间隔、指标定义及测试限制。
- 提交前检查 `git diff` 与 `git diff --cached`，确认未包含运行数据或无关改动。
- 公开问题只使用合成文本和匿名截图。不要提交个人剪贴板、API Key、数据库、日志或备份。

在 GitHub 邮箱设置中开启提交邮箱隐私，并使用 GitHub 提供的 `noreply` 地址提交。不要为了修正当前文档而擅自重写已有公共历史。

## 问题与安全报告

普通问题请通过 [Issues](https://github.com/Know5/Clipbox/issues) 提供版本、系统、最短复现步骤和预期行为。敏感安全问题请遵循 [SECURITY.md](SECURITY.md)，不要先在公开 Issue 中粘贴细节或凭据。
