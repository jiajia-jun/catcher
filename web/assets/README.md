# Catcher 官网媒体素材替换说明

`web/` 目录当前为实机演示视频与软件截图预留了四处空白占位框，放入真实文件并替换对应的 `.media-placeholder-box` 即可上线展示。

## 预留文件规格

| 位置 | 建议路径 | 推荐规格 | 建议内容 |
| --- | --- | --- | --- |
| 首屏主演示视频 | `web/assets/hero-demo.mp4` | 1920×1080 或 1920×1200（16:9 / 16:10），MP4 / WebM | 勾选平台 → 并发刷新进度 → 课程搜索筛选 → 点击标题直达提交页 |
| 工作流步骤 01 截图 | `web/assets/step-login.webp` | 1200×800 WebP / PNG | 扫码绑定或浏览器 Session 导入弹窗 |
| 工作流步骤 02 截图 | `web/assets/step-refresh.webp` | 1440×900 WebP / PNG | 单行平台概览卡 + 刷新进度与待交统计 |
| 工作流步骤 03 截图 | `web/assets/step-table.webp` | 1440×900 WebP / PNG | 作业总表 + 手动标记状态菜单 + 撤销提示 |
| 社交分享封面（可选） | `web/og-cover.png` | 1200×630 PNG / WebP | 对应 `og:image` 与 `twitter:image` |

## 替换示例

将 `web/index.html` 中对应的 `.media-placeholder-box` 替换为标准媒体标签：

```html
<video controls muted playsinline preload="metadata" poster="./assets/hero-poster.webp" style="width: 100%; height: 100%; object-fit: cover; border-radius: 12px;">
  <source src="./assets/hero-demo.mp4" type="video/mp4">
</video>
```

截图位置可直接替换为响应式图片标签：

```html
<img src="./assets/step-login.webp" alt="Catcher 扫码绑定与会话导入弹窗" loading="lazy" style="width: 100%; height: 100%; object-fit: cover; border-radius: 12px;">
```
