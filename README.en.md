<div align="center">

<img src="docs/images/readme/intro-en.svg" width="840" alt="ArcMD — A local Markdown editor inspired by Arc">

[简体中文](README.md) · English · [Website](https://arcmd.wl.do/en/) · [CLI Docs](https://arcmd.wl.do/en/cli/) · [Roadmap](https://github.com/Ciao1019/ArcMD/issues/80)

<a href="mygo.json"><img src="https://img.shields.io/badge/version-0.9.5-F21158" alt="Version 0.9.5"></a>
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-F25F11" alt="macOS, Windows, Linux and Android">
<a href="https://github.com/egoist/mygo"><img src="https://img.shields.io/badge/built%20with-Go%20%2B%20MyGo-00ADD8?logo=go&amp;logoColor=white" alt="Built natively with Go and MyGo"></a>
<a href=".github/workflows/build.yml"><img src="https://img.shields.io/badge/CI-GitHub%20Actions-2088ff?logo=githubactions&amp;logoColor=white" alt="CI workflow configuration"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-C912D6" alt="MIT License"></a>

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/arcmd)

<a href="https://trendshift.io/repositories/347199?utm_source=trendshift-badge&amp;utm_medium=badge&amp;utm_campaign=badge-trendshift-347199" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/trendshift/repositories/347199/daily?language=Go" alt="Ciao1019/ArcMD | Trendshift" width="250" height="55"/></a>
<a href="https://hellogithub.com/repository/Ciao1019/ArcMD" target="_blank"><img src="https://api.hellogithub.com/v1/widgets/recommend.svg?rid=882a0f4bf23e4cfe90cf8cf3395beaf6&claim_uid=OTFpImdJ2BM4aef" alt="Featured｜HelloGitHub" width="250" height="54" /></a>

<br>

<a href="https://github.com/Ciao1019/ArcMD/releases"><img src="docs/images/download-macos-en.svg" height="56" alt="Download ArcMD for macOS"></a>
<a href="https://github.com/Ciao1019/ArcMD/releases"><img src="docs/images/download-windows-en.svg" height="56" alt="Download ArcMD for Windows"></a>
<a href="https://github.com/Ciao1019/ArcMD/releases"><img src="docs/images/download-linux-en.svg" height="56" alt="Download ArcMD for Linux"></a>

<sub>Version 0.9.5 · <a href="https://github.com/Ciao1019/ArcMD/releases">All Releases</a> · <a href="docs/building.md">Build from Source</a> · <a href="docs/plugins.md">Plugins</a> · <a href="docs/architecture.md">Architecture</a></sub>

</div>

<br>

https://github.com/user-attachments/assets/3054c150-eaed-4c51-ad8c-69cd7e30afee

<table>
  <tr>
    <td width="76" align="center" valign="middle">
      <a href="https://kestray.wl.do"><img src="https://kestray.wl.do/media/kestray-64.png" width="52" height="52" alt="Kestray" /></a>
    </td>
    <td>
      <strong>✨ Enjoying ArcMD? Check out my other product: <a href="https://kestray.wl.do">Kestray</a></strong><br>
      Hit a shortcut to find any clue on your computer — files, semantic matches by meaning, words spoken in voice recordings, and that exact subtitle line in a video. <strong>A phrase, a voice clip, a frame of subtitles — there in milliseconds.</strong><br><br>
      <a href="https://kestray.wl.do"><img src="https://img.shields.io/badge/Try_Kestray-kestray.wl.do-F25F11" alt="Try Kestray" /></a>
    </td>
  </tr>
</table>

## Homebrew

The notarized desktop app requires macOS 13 or later and links the `arcmd` CLI.

```sh
brew install --cask ciao1019/tap/arcmd
```

The standalone CLI runs on macOS 13 or later and on Linux. Skip this step if you installed the desktop cask.

```sh
brew install ciao1019/tap/arcmd-cli
```

## Viewing and annotating images

Open an image in a document or a knowledge card cover to zoom, pan, or browse the gallery. Use the annotation tools to add freehand strokes, arrows, rectangles, ellipses, or text. **Save Copy** keeps the original file and all its references intact.

When cropping, rotating, or annotating a shared local PNG or JPEG, review the references before overwriting. **Current Reference Only** creates a new file and updates the selected occurrence. **All References** replaces the original file after backing it up in Recently Deleted.

ArcMD checks references again before overwriting. If the list changes while you review it, you’ll see the updated list. If the original cannot be decoded, you can retry or save a copy from the preview. A failed crop keeps your selection.

When you quick-edit a card in the library or picker, image changes stay in the draft until you save the card. Cancel discards those changes. Files you explicitly created with **Save Copy** remain on disk. ArcMD stops the save if the card has changed elsewhere.

## Knowledge cards

Open **Library → Knowledge Cards** to organize reusable notes. Each card is a Markdown file in the Space’s `卡片/` folder.

- Embed a card to follow its edits, or insert its content as independently editable blocks. Embedding across Spaces creates a local copy with the required images.
- Drag two compact cards together to share a row. The right margin shows one bookmark indicator while the sidebar keeps each bookmark separate. Tall cards use a medium-height preview and placeholder during a drag.
- Drag the cover to position the crop or show the entire image. Cover settings apply to all references to the same card.
- When deleting a card, you can include unshared image attachments. ArcMD checks references again on confirmation and keeps images in use elsewhere.

## Performance

Across **100 consecutive operations** in a mixed document of **1 million characters, 549 chapters, 500 tables, and 9,912 table cells** (median across three fresh processes):

| Scenario | CPU scene P50 | CPU scene P95 | Event + scene P50 | Allocation / op |
| --- | ---: | ---: | ---: | ---: |
| ⌨️ Body typing | **0.107 ms** | **0.159 ms** | **0.114 ms** | **0.030 MB** |
| ⌫ Backspace | **0.060 ms** | **0.106 ms** | **0.067 ms** | **0.016 MB** |
| 🔍 Typing with Find open | **0.102 ms** | **0.154 ms** | **0.107 ms** | **0.030 MB** |
| 🈳 Repeated IME candidate updates | **0.117 ms** | **0.156 ms** | **0.120 ms** | **0.042 MB** |
| 🖱️ Scrolling (4,000 DIP) | **0.340 ms** | **2.143 ms** | **0.341 ms** | **0.331 MB** |

> A 120 Hz display budgets **8.3 ms** per frame. Allocation / op reflects temporary allocation volume per operation, not resident memory.

<details>
<summary>Environment & benchmark notes</summary>

- **Setup**: Apple M5 / 24 GiB, macOS 26.5.1, Go 1.27.3, MyGo v1.0.0-beta.4, `CGO_ENABLED=0`.
- **Scope**: Measures CPU scene construction through a headless host running the normal frame pipeline; excludes OS input dispatch, GPU rasterization/presentation, and display latency.
- **Reproduce**: [Performance report](docs/performance.md) · [Benchmark harness](tools/perf/README.md).

</details>

## Contributors

[![Ciao1019/ArcMD on GitRanks: contributors](https://gitranks.com/badge/repo/Ciao1019/ArcMD/contributors-wall.svg?rows=5)](https://gitranks.com/repo/Ciao1019/ArcMD)

## Buy Me a Coffee

<div align="center">

<img src="docs/images/readme/sponsor-wechat-en.png" width="680" alt="Buy Me a Coffee — WeChat Reward Code for Cizai_" />

<br>

<sub>If ArcMD helps your workflow, starring the repo with a ⭐ is also a wonderful way to support the project.</sub>

<sub>💖 <a href="https://github.com/Ciao1019/ArcMD/issues/278">See our supporters</a></sub>

</div>

## Star History

<div align="center">

<a href="https://www.star-history.com/?repos=ciao1019%2Farcmd&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=ciao1019/arcmd&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=ciao1019/arcmd&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=ciao1019/arcmd&type=date&legend=top-left" />
 </picture>
</a>

</div>

## Acknowledgements & License

Thanks to the [LinuxDo](https://linux.do/) community for its support. See [AGENTS.md](AGENTS.md) for contributor conventions.

ArcMD is open source under the [MIT License](LICENSE). Third-party notices and licenses are preserved in [third_party](third_party/).
