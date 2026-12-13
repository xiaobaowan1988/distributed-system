# 从零推导分布式系统的挑战（电子书）

以一个账户余额服务为例，从一台机器出发，分十一步（第 0 步到第 10 步）推导分布式系统会遇到的问题和对策。
每一章在推导之后有两节：

- **在代码里**：这一步对应本仓库的哪个包，关键代码是什么。
- **跑一跑**：`go run ./cmd/sim -step N` 的真实输出（种子 1）。

文件：

- `从零推导分布式系统的挑战.epub`：电子书，可在 Kindle（经“发送到 Kindle”）、Kobo、文石、Apple Books 等阅读器上阅读
- `book.md`：正文源文件
- `meta.yaml`：书名、语言等元数据
- `style.css`：电子书样式
- `refresh.py`：代码改动后，重新运行各步演示，更新书里“跑一跑”的输出

更新并重新生成（在仓库根目录）：

```
python3 docs/ebook/refresh.py
cd docs/ebook
LC_ALL=C.UTF-8 pandoc meta.yaml book.md -f markdown -o 从零推导分布式系统的挑战.epub \
  --toc --toc-depth=1 --split-level=1 --css=style.css
```

网页版（GitHub Pages）也由 `book.md` 生成，改完书后在仓库根目录运行：

```
python3 scripts/build_site.py
```

注意：粗体的结尾 `**` 不要紧跟在中文标点后面再接文字（如 `**结论。**接着`），
pandoc 不会把它识别为粗体；把标点移到 `**` 外面（`**结论**。接着`）。
