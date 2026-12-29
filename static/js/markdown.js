/**
 * markdown.js 实现 Markdown 实时编辑预览、分隔条拖动调整宽度、Showdown 选项面板、
 * 分享链接、阅读模式、新标签页预览、客户端 Html2pdf 导出与后端 PDF 导出。
 */
(function () {
    'use strict';

    var I18n = window.I18n;

    /**
     * 获取当前语言的翻译文案。
     * key 为字典键名；params 为可选的占位参数。
     */
    function t(key, params) {
        return I18n.t(key, params);
    }

    var STORAGE_KEY = 'tool-gin:markdown-options';
    var SPLIT_STORAGE_KEY = 'tool-gin:markdown-split';
    // 分隔条两侧面板的最小宽度（像素）
    var MIN_PANE_WIDTH = 220;
    // 键盘方向键调整分隔比例的步长，按住 Shift 使用较大步长
    var SPLIT_KEY_STEP = 0.02;
    var SPLIT_KEY_STEP_LARGE = 0.1;
    // Html2pdf 导出页面参数：A4 纵向（jsPDF 中 A4 为 595.28 × 841.89 pt）、0.5 英寸页边距
    var PDF_PAGE = {
        format: 'a4',
        orientation: 'portrait',
        unit: 'in',
        margin: 0.5
    };
    // 可打印区域宽度对应的 CSS 像素（1in = 96px），导出容器取相同宽度，避免超出 html2pdf 页面容器被裁剪
    var PDF_CONTENT_WIDTH_PX = Math.floor((595.28 / 72 - PDF_PAGE.margin * 2) * 96);

    // 与 demo 一致的默认选项，覆盖 Showdown 自带的默认值
    var DEFAULT_OPTIONS = {
        omitExtraWLInCodeBlocks: true,
        noHeaderId: false,
        parseImgDimensions: true,
        simplifiedAutoLink: true,
        literalMidWordUnderscores: true,
        strikethrough: true,
        tables: true,
        tablesHeaderId: false,
        ghCodeBlocks: true,
        tasklists: true,
        smoothLivePreview: true,
        prefixHeaderId: false,
        disableForced4SpacesIndentedSublists: false,
        ghCompatibleHeaderId: true,
        smartIndentationFix: false,
        headerLevelStart: 3
    };

    var editor = document.getElementById('editor');
    var preview = document.getElementById('preview');
    var workspace = document.getElementById('workspace');
    var splitter = document.getElementById('splitter');
    var toggleOptionsButton = document.getElementById('toggle-options');
    var optionsPanel = document.getElementById('options-panel');
    var optionsBackdrop = document.getElementById('options-backdrop');
    var optionsList = document.getElementById('options-list');
    var closeOptionsButton = document.getElementById('close-options');
    var getLinkButton = document.getElementById('get-link');
    var readerModeButton = document.getElementById('reader-mode');
    var readerExitButton = document.getElementById('reader-exit');
    var newTabButton = document.getElementById('new-tab');
    var html2pdfButton = document.getElementById('export-html2pdf');
    var weasyprintButton = document.getElementById('export-weasyprint');
    var shareModal = document.getElementById('share-modal');
    var shareLinkInput = document.getElementById('share-link');
    var closeShareButton = document.getElementById('close-share');
    var toast = document.getElementById('toast');

    var converter = null;
    var optionDefs = [];
    // 当前内容是否为未修改的示例文档，切换语言时自动替换为对应语言示例
    var isSample = true;
    var renderTimer = null;
    var toastTimer = null;
    var lastFocus = null;
    var html2pdfBusy = false;
    var backendBusy = false;
    // 当前期望的左栏占比与拖动中的指针信息
    var splitRatio = 0.5;
    var splitDrag = null;

    /**
     * 限制标题起始级别在 1-6 之间。
     * value 为待校验的值；返回合法整数。
     */
    function clampHeaderLevel(value) {
        var n = parseInt(value, 10);
        if (!Number.isFinite(n) || n < 1) {
            return 1;
        }
        if (n > 6) {
            return 6;
        }
        return n;
    }

    /**
     * 读取 localStorage 中保存的选项，解析失败或不存在时返回空对象。
     */
    function loadSavedOptions() {
        try {
            var raw = window.localStorage.getItem(STORAGE_KEY);
            if (!raw) {
                return {};
            }
            var parsed = JSON.parse(raw);
            return parsed && typeof parsed === 'object' ? parsed : {};
        } catch (e) {
            return {};
        }
    }

    /**
     * 将当前选项值保存到 localStorage。
     */
    function saveOptions() {
        var data = {};
        for (var i = 0; i < optionDefs.length; i++) {
            data[optionDefs[i].name] = optionDefs[i].value;
        }
        try {
            window.localStorage.setItem(STORAGE_KEY, JSON.stringify(data));
        } catch (e) {
            // 存储不可用时忽略，不影响当前会话
        }
    }

    /**
     * 根据选项默认值定义判断控件类型。
     * name 为选项名；def 为 Showdown 默认选项定义；value 为合并后的默认值。
     */
    function optionType(name, def, value) {
        if (name === 'headerLevelStart') {
            return 'integer';
        }
        if (typeof value === 'boolean') {
            return 'boolean';
        }
        if (typeof value === 'number') {
            return 'integer';
        }
        if (def && def.type === 'boolean') {
            return 'boolean';
        }
        if (def && def.type === 'integer') {
            return 'integer';
        }
        return 'string';
    }

    /**
     * 按控件类型规范化选项值。
     * name 为选项名；type 为控件类型；value 为原始值。
     */
    function normalizeOptionValue(name, type, value) {
        if (type === 'boolean') {
            return !!value;
        }
        if (type === 'integer') {
            if (name === 'headerLevelStart') {
                return clampHeaderLevel(value);
            }
            var num = Number(value);
            return Number.isFinite(num) ? num : 0;
        }
        if (value === false || value === null || value === undefined) {
            return '';
        }
        return String(value);
    }

    /**
     * 根据 Showdown 默认选项、默认覆盖值与本地保存值构建选项定义列表。
     */
    function buildOptionDefs() {
        var defaults = (window.showdown && window.showdown.getDefaultOptions(false)) || {};
        var saved = loadSavedOptions();
        var defs = [];
        var seen = {};

        Object.keys(defaults).forEach(function (name) {
            if (name === 'sanitize') {
                return;
            }
            var def = defaults[name] || {};
            var hasOverride = Object.prototype.hasOwnProperty.call(DEFAULT_OPTIONS, name);
            var value = hasOverride ? DEFAULT_OPTIONS[name] : def.defaultValue;
            var type = optionType(name, def, value);
            value = normalizeOptionValue(name, type, value);
            if (Object.prototype.hasOwnProperty.call(saved, name)) {
                value = normalizeOptionValue(name, type, saved[name]);
            }
            defs.push({name: name, type: type, value: value});
            seen[name] = true;
        });

        // 补充 Showdown 默认选项列表中不存在的自定义默认项
        Object.keys(DEFAULT_OPTIONS).forEach(function (name) {
            if (seen[name]) {
                return;
            }
            var value = DEFAULT_OPTIONS[name];
            var type = optionType(name, null, value);
            value = normalizeOptionValue(name, type, value);
            if (Object.prototype.hasOwnProperty.call(saved, name)) {
                value = normalizeOptionValue(name, type, saved[name]);
            }
            defs.push({name: name, type: type, value: value});
        });

        return defs;
    }

    /**
     * 创建 Showdown 转换器，关闭内置 sanitize，统一由 DOMPurify 清洗输出。
     */
    function createConverter() {
        var opts = {sanitize: false, extensions: []};
        for (var i = 0; i < optionDefs.length; i++) {
            opts[optionDefs[i].name] = optionDefs[i].value;
        }
        converter = new window.showdown.Converter(opts);
    }

    /**
     * 获取选项的本地化说明，无说明时返回空串。
     * name 为 Showdown 选项名。
     */
    function optionDescription(name) {
        var key = 'options.' + name;
        var text = t(key);
        return text === key ? '' : text;
    }

    /**
     * 渲染选项面板内容。
     */
    function renderOptionsList() {
        optionsList.innerHTML = '';
        optionDefs.forEach(function (def) {
            var desc = optionDescription(def.name);
            var inputId = 'opt-' + def.name;

            if (def.type === 'boolean') {
                var item = document.createElement('div');
                item.className = 'option-item';

                var label = document.createElement('label');
                label.htmlFor = inputId;

                var checkbox = document.createElement('input');
                checkbox.type = 'checkbox';
                checkbox.id = inputId;
                checkbox.checked = def.value;
                checkbox.addEventListener('change', function () {
                    def.value = checkbox.checked;
                    onOptionChanged(def);
                });

                var textWrap = document.createElement('span');
                var nameEl = document.createElement('code');
                nameEl.className = 'option-name';
                nameEl.textContent = def.name;
                textWrap.appendChild(nameEl);
                if (desc) {
                    var descEl = document.createElement('span');
                    descEl.className = 'option-desc';
                    descEl.textContent = desc;
                    textWrap.appendChild(descEl);
                }

                label.appendChild(checkbox);
                label.appendChild(textWrap);
                item.appendChild(label);
                optionsList.appendChild(item);
                return;
            }

            var row = document.createElement('div');
            row.className = 'option-row';

            var rowLabel = document.createElement('label');
            rowLabel.htmlFor = inputId;
            var rowName = document.createElement('code');
            rowName.className = 'option-name';
            rowName.textContent = def.name;
            rowLabel.appendChild(rowName);
            if (desc) {
                var rowDesc = document.createElement('span');
                rowDesc.className = 'option-desc';
                rowDesc.textContent = desc;
                rowLabel.appendChild(rowDesc);
            }
            row.appendChild(rowLabel);

            var input = document.createElement('input');
            input.id = inputId;
            input.className = 'option-input';
            if (def.type === 'integer') {
                input.type = 'number';
                if (def.name === 'headerLevelStart') {
                    input.min = '1';
                    input.max = '6';
                }
                input.value = def.value;
            } else {
                input.type = 'text';
                input.value = def.value;
            }
            input.addEventListener('change', function () {
                def.value = normalizeOptionValue(def.name, def.type, input.value);
                input.value = def.value;
                onOptionChanged(def);
            });
            row.appendChild(input);
            optionsList.appendChild(row);
        });
    }

    /**
     * 选项变更后同步到转换器、持久化并刷新预览。
     * def 为发生变化的选项定义。
     */
    function onOptionChanged(def) {
        if (converter) {
            converter.setOption(def.name, def.value);
        }
        saveOptions();
        renderPreview();
    }

    /**
     * 清洗 Showdown 生成的 HTML。
     * html 为原始 HTML 字符串；返回清洗后的 HTML。
     */
    function sanitizeHtml(html) {
        if (window.DOMPurify && typeof window.DOMPurify.sanitize === 'function') {
            return window.DOMPurify.sanitize(html, {USE_PROFILES: {html: true}});
        }
        return html;
    }

    /**
     * 将编辑器内容转换为 HTML 并写入预览区。
     */
    function renderPreview() {
        if (!converter) {
            return;
        }
        var raw = converter.makeHtml(editor.value || '');
        preview.innerHTML = sanitizeHtml(raw);
    }

    /**
     * 防抖刷新预览，避免连续输入时频繁重绘。
     */
    function scheduleRender() {
        if (renderTimer) {
            window.clearTimeout(renderTimer);
        }
        renderTimer = window.setTimeout(function () {
            renderTimer = null;
            renderPreview();
        }, 80);
    }

    /**
     * 展示轻提示。
     * message 为提示文案；isError 为 true 时使用错误样式。
     */
    function showToast(message, isError) {
        if (toastTimer) {
            window.clearTimeout(toastTimer);
            toastTimer = null;
        }
        toast.textContent = message;
        toast.className = isError ? 'toast error' : 'toast';
        toast.hidden = false;
        toastTimer = window.setTimeout(function () {
            toast.hidden = true;
            toastTimer = null;
        }, 3000);
    }

    /**
     * 限制分隔比例，保证两侧面板不小于最小宽度。
     * ratio 为期望的左栏占比；返回当前容器宽度下合法的比例。
     */
    function clampSplitRatio(ratio) {
        var style = window.getComputedStyle(workspace);
        var paddingLeft = parseFloat(style.paddingLeft) || 0;
        var paddingRight = parseFloat(style.paddingRight) || 0;
        var usable = workspace.clientWidth - paddingLeft - paddingRight - splitter.offsetWidth;
        if (!Number.isFinite(usable) || usable <= 0) {
            return 0.5;
        }
        var minRatio = MIN_PANE_WIDTH / usable;
        if (minRatio >= 0.5) {
            return 0.5;
        }
        if (ratio < minRatio) {
            return minRatio;
        }
        if (ratio > 1 - minRatio) {
            return 1 - minRatio;
        }
        return ratio;
    }

    /**
     * 将分隔比例应用到布局并同步无障碍属性。
     * ratio 为期望的左栏占比，实际应用前会按最小宽度限制。
     */
    function applySplitRatio(ratio) {
        var applied = clampSplitRatio(ratio);
        workspace.style.setProperty('--split-ratio', applied.toFixed(4));
        splitter.setAttribute('aria-valuenow', String(Math.round(applied * 100)));
    }

    /**
     * 保存分隔比例到 localStorage，存储不可用时忽略。
     * ratio 为左栏占比。
     */
    function saveSplitRatio(ratio) {
        try {
            window.localStorage.setItem(SPLIT_STORAGE_KEY, ratio.toFixed(4));
        } catch (e) {
            // 存储不可用时忽略，不影响当前会话
        }
    }

    /**
     * 读取 localStorage 中保存的分隔比例，不存在或非法时返回默认值 0.5。
     */
    function loadSplitRatio() {
        try {
            var raw = parseFloat(window.localStorage.getItem(SPLIT_STORAGE_KEY));
            if (Number.isFinite(raw) && raw > 0 && raw < 1) {
                return raw;
            }
        } catch (e) {
            // 存储不可用时使用默认比例
        }
        return 0.5;
    }

    /**
     * 根据指针横坐标更新分隔比例。
     * clientX 为指针在视口中的横坐标。
     */
    function updateSplitFromPointer(clientX) {
        var ratio = (clientX - splitDrag.contentLeft - splitDrag.splitterWidth / 2) / splitDrag.usableWidth;
        splitRatio = clampSplitRatio(ratio);
        applySplitRatio(splitRatio);
    }

    /**
     * 开始拖动分隔条。
     * event 为分隔条上的 pointerdown 事件。
     */
    function startSplitDrag(event) {
        if (event.button !== 0) {
            return;
        }
        event.preventDefault();
        var style = window.getComputedStyle(workspace);
        var paddingLeft = parseFloat(style.paddingLeft) || 0;
        var paddingRight = parseFloat(style.paddingRight) || 0;
        splitDrag = {
            pointerId: event.pointerId,
            contentLeft: workspace.getBoundingClientRect().left + paddingLeft,
            splitterWidth: splitter.offsetWidth,
            usableWidth: workspace.clientWidth - paddingLeft - paddingRight - splitter.offsetWidth
        };
        splitter.classList.add('dragging');
        document.body.classList.add('splitter-dragging');
        splitter.setPointerCapture(event.pointerId);
        splitter.focus();
    }

    /**
     * 拖动分隔条过程中更新比例。
     * event 为分隔条上的 pointermove 事件。
     */
    function moveSplitDrag(event) {
        if (!splitDrag || event.pointerId !== splitDrag.pointerId) {
            return;
        }
        updateSplitFromPointer(event.clientX);
    }

    /**
     * 结束拖动分隔条并保存比例。
     * event 为分隔条上的 pointerup 或 pointercancel 事件。
     */
    function endSplitDrag(event) {
        if (!splitDrag || event.pointerId !== splitDrag.pointerId) {
            return;
        }
        if (splitter.hasPointerCapture(event.pointerId)) {
            splitter.releasePointerCapture(event.pointerId);
        }
        splitDrag = null;
        splitter.classList.remove('dragging');
        document.body.classList.remove('splitter-dragging');
        saveSplitRatio(splitRatio);
    }

    /**
     * 使用键盘调整分隔条位置。
     * event 为分隔条上的 keydown 事件。
     */
    function handleSplitterKeydown(event) {
        var step = event.shiftKey ? SPLIT_KEY_STEP_LARGE : SPLIT_KEY_STEP;
        var ratio = splitRatio;
        if (event.key === 'ArrowLeft') {
            ratio -= step;
        } else if (event.key === 'ArrowRight') {
            ratio += step;
        } else if (event.key === 'Home') {
            ratio = 0;
        } else if (event.key === 'End') {
            ratio = 1;
        } else {
            return;
        }
        event.preventDefault();
        splitRatio = clampSplitRatio(ratio);
        applySplitRatio(splitRatio);
        saveSplitRatio(splitRatio);
    }

    /**
     * 转义 HTML 特殊字符。
     * text 为待转义文本；返回安全文本。
     */
    function escapeHtml(text) {
        return String(text).replace(/[&<>"']/g, function (ch) {
            return {'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}[ch];
        });
    }

    /**
     * 加载指定语言的示例文档。
     * lang 为 "zh" 或 "en"。
     */
    function loadSample(lang) {
        return fetch('/static/md/sample-' + lang + '.md').then(function (response) {
            if (!response.ok) {
                throw new Error('sample load failed');
            }
            return response.text();
        }).then(function (text) {
            editor.value = text;
            isSample = true;
            renderPreview();
        }).catch(function () {
            showToast(t('markdown.error.loadSample'), true);
        });
    }

    /**
     * 解析 URL hash 中的 Markdown 文本。
     * 无 hash 时返回空串。
     */
    function textFromHash() {
        if (!window.location.hash) {
            return '';
        }
        try {
            return decodeURIComponent(window.location.hash.replace(/^#!(\/)?/, ''));
        } catch (e) {
            return '';
        }
    }

    /**
     * 初始化编辑器内容：优先读取分享链接 hash，否则加载当前语言示例文档。
     */
    function initContent() {
        var hashText = textFromHash();
        if (hashText) {
            editor.value = hashText;
            isSample = false;
            renderPreview();
            return;
        }
        editor.value = '';
        renderPreview();
        loadSample(I18n.getLang());
    }

    /**
     * 打开选项面板。
     */
    function openOptions() {
        optionsPanel.classList.add('open');
        optionsPanel.setAttribute('aria-hidden', 'false');
        optionsBackdrop.hidden = false;
        toggleOptionsButton.setAttribute('aria-expanded', 'true');
    }

    /**
     * 关闭选项面板。
     */
    function closeOptions() {
        optionsPanel.classList.remove('open');
        optionsPanel.setAttribute('aria-hidden', 'true');
        optionsBackdrop.hidden = true;
        toggleOptionsButton.setAttribute('aria-expanded', 'false');
    }

    /**
     * 打开分享链接弹窗并选中链接文本。
     */
    function openShareModal() {
        var link = window.location.origin + window.location.pathname + '#!/' + encodeURIComponent(editor.value);
        shareLinkInput.value = link;
        shareModal.hidden = false;
        lastFocus = document.activeElement;
        shareLinkInput.focus();
        shareLinkInput.select();
    }

    /**
     * 关闭分享链接弹窗。
     * restoreFocus 为 true 时把焦点还原到打开前的元素。
     */
    function closeShareModal(restoreFocus) {
        shareModal.hidden = true;
        if (restoreFocus && lastFocus && typeof lastFocus.focus === 'function') {
            lastFocus.focus();
        }
        lastFocus = null;
    }

    /**
     * 切换阅读模式。
     * on 为 true 时进入阅读模式，否则退出。
     */
    function setReaderMode(on) {
        document.body.classList.toggle('reader-mode', on);
        readerExitButton.hidden = !on;
        readerModeButton.setAttribute('aria-pressed', on ? 'true' : 'false');
        if (on) {
            closeOptions();
        }
    }

    /**
     * 构造包含预览正文与内联样式的独立 HTML 文档。
     * 返回值用于新标签页预览与后端 PDF 导出。
     */
    function buildStandaloneHTML() {
        var styleEl = document.getElementById('markdown-body-style');
        var bodyCss = styleEl ? styleEl.textContent : '';
        var pageCss = 'html,body{margin:0;padding:0;background:#fff;}' +
            'body{padding:40px 32px;box-sizing:border-box;}' +
            '.markdown-body{max-width:860px;margin:0 auto;}' +
            '@media print{body{padding:0;}}';
        var lang = I18n.getLang() === 'zh' ? 'zh-CN' : 'en';
        return '<!DOCTYPE html><html lang="' + lang + '"><head><meta charset="UTF-8">' +
            '<meta name="viewport" content="width=device-width, initial-scale=1.0">' +
            '<title>' + escapeHtml(t('markdown.title')) + '</title>' +
            '<style>' + bodyCss + '\n' + pageCss + '</style></head><body>' +
            '<article class="markdown-body">' + preview.innerHTML + '</article></body></html>';
    }

    /**
     * 在新标签页打开当前预览内容。
     */
    function openNewTabPreview() {
        var blob = new Blob([buildStandaloneHTML()], {type: 'text/html;charset=utf-8'});
        var url = URL.createObjectURL(blob);
        var win = window.open(url, '_blank');
        if (!win) {
            URL.revokeObjectURL(url);
            showToast(t('markdown.error.popupBlocked'), true);
            return;
        }
        window.setTimeout(function () {
            URL.revokeObjectURL(url);
        }, 60000);
    }

    /**
     * 按标题层级向 PDF 大纲添加书签。
     * pdf 为 jsPDF 实例；root 为包含标题的导出容器元素。
     */
    function addOutlines(pdf, root) {
        if (!pdf || !pdf.outline || typeof pdf.outline.add !== 'function') {
            return;
        }
        var outline = pdf.outline;
        var levelTrackers = {};
        var headers = root.querySelectorAll('h1, h2, h3, h4, h5');
        var pageHeight = pdf.internal.pageSize.getHeight();
        var totalPages = pdf.internal.getNumberOfPages() || 1;
        // 每页可打印高度对应的 CSS 像素（1in = 96px），与 html2pdf 按页切片的高度一致
        var pxPerPage = (pageHeight - PDF_PAGE.margin * 2) * 96;
        if (!Number.isFinite(pxPerPage) || pxPerPage <= 0) {
            pxPerPage = 1000;
        }

        for (var i = 0; i < headers.length; i++) {
            var header = headers[i];
            var title = header.innerText || header.textContent || '';
            var level = parseInt(header.tagName.substring(1), 10);
            var pageNumber = Math.floor(header.offsetTop / pxPerPage) + 1;
            // 估算页码限制在实际页数范围内，避免 jsPDF 渲染大纲时报错
            if (pageNumber < 1) {
                pageNumber = 1;
            } else if (pageNumber > totalPages) {
                pageNumber = totalPages;
            }
            var parent = null;
            for (var l = level - 1; l >= 2; l--) {
                if (levelTrackers[l]) {
                    parent = levelTrackers[l];
                    break;
                }
            }
            var node = null;
            try {
                node = outline.add(parent, title, {pageNumber: pageNumber});
            } catch (e) {
                node = null;
            }
            levelTrackers[level] = node;
            for (var j = level + 1; j <= 5; j++) {
                levelTrackers[j] = null;
            }
        }
    }

    /**
     * 使用客户端 html2pdf 导出当前预览，并在新标签页打开。
     */
    function exportHtml2pdf() {
        if (html2pdfBusy) {
            return;
        }
        if (typeof window.html2pdf !== 'function' || !converter) {
            showToast(t('markdown.error.html2pdf'), true);
            return;
        }
        html2pdfBusy = true;
        html2pdfButton.disabled = true;

        // 使用独立导出容器，避免工具栏、选项面板等页面 UI 进入 PDF；
        // 容器必须保持正常文档流定位，否则 html2pdf 测量高度为 0。
        // 外层用 0 高度裁剪的 fixed 包裹层隐藏容器：不撑高页面、不显示内容，
        // 且不把定位样式加在容器上（html2pdf 克隆容器后会强制 relative 定位，
        // 加在容器上的偏移会导致克隆体移出画布、生成空白 PDF）。
        var holder = document.createElement('div');
        holder.style.cssText = 'position:fixed;left:0;top:0;width:0;height:0;' +
            'overflow:hidden;pointer-events:none;';
        var container = document.createElement('div');
        // 宽度取页面可打印区域宽度，超出会被 html2pdf 页面容器裁掉右侧内容
        container.style.cssText = 'width:' + PDF_CONTENT_WIDTH_PX + 'px;' +
            'box-sizing:border-box;background:#fff;';
        var article = document.createElement('article');
        article.className = 'markdown-body';
        article.innerHTML = preview.innerHTML;
        container.appendChild(article);
        holder.appendChild(container);
        document.body.appendChild(holder);

        var opt = {
            margin: PDF_PAGE.margin,
            filename: 'markdown.pdf',
            image: {type: 'jpeg', quality: 0.98},
            // scale 3 像素量为 2 的 2.25 倍，长文导出慢且画布超过浏览器上限时会静默生成空白 PDF
            html2canvas: {scale: 2},
            jsPDF: {
                unit: PDF_PAGE.unit,
                format: PDF_PAGE.format,
                orientation: PDF_PAGE.orientation
            },
            enableLinks: true
        };

        /**
         * 清理导出容器并恢复按钮状态。
         */
        function finish() {
            if (holder.parentNode) {
                holder.parentNode.removeChild(holder);
            }
            html2pdfBusy = false;
            html2pdfButton.disabled = false;
        }

        window.html2pdf().set(opt).from(container).toContainer().toCanvas().toPdf().get('pdf').then(function (pdf) {
            addOutlines(pdf, article);
            var url = pdf.output('bloburl');
            window.open(url, '_blank');
        }).then(finish, function (err) {
            console.error('html2pdf export failed', err);
            finish();
            showToast(t('markdown.error.html2pdf'), true);
        });
    }

    /**
     * 通过后端 /html2pdf 导出当前预览并下载文件，页面参数与客户端 Html2pdf 导出一致。
     */
    function exportBackend() {
        if (backendBusy) {
            return;
        }
        backendBusy = true;
        weasyprintButton.disabled = true;

        // /html2pdf 以毫米为单位接收边距，PDF_PAGE.margin 以英寸配置
        var marginMm = String(PDF_PAGE.margin * 25.4);
        var form = new FormData();
        form.append('html_file', new Blob([buildStandaloneHTML()], {type: 'text/html; charset=utf-8'}), 'markdown.html');
        form.append('page_size', PDF_PAGE.format);
        form.append('orientation', PDF_PAGE.orientation);
        form.append('margin_top', marginMm);
        form.append('margin_bottom', marginMm);
        form.append('margin_left', marginMm);
        form.append('margin_right', marginMm);
        form.append('converter', 'gopdfgo');

        fetch('/html2pdf', {
            method: 'POST',
            headers: {'X-Lang': I18n.getLang()},
            body: form
        }).then(function (response) {
            if (!response.ok) {
                throw new Error(t('markdown.error.backend'));
            }
            return response.blob();
        }).then(function (blob) {
            var url = URL.createObjectURL(blob);
            var anchor = document.createElement('a');
            anchor.href = url;
            anchor.download = 'markdown.pdf';
            document.body.appendChild(anchor);
            anchor.click();
            anchor.remove();
            window.setTimeout(function () {
                URL.revokeObjectURL(url);
            }, 10000);
        }).catch(function (err) {
            if (err instanceof TypeError) {
                showToast(t('markdown.error.backendNetwork'), true);
            } else {
                showToast((err && err.message) || t('markdown.error.backend'), true);
            }
        }).then(function () {
            backendBusy = false;
            weasyprintButton.disabled = false;
        });
    }

    // 编辑器输入时退出示例状态并防抖刷新预览
    editor.addEventListener('input', function () {
        isSample = false;
        scheduleRender();
    });

    toggleOptionsButton.addEventListener('click', function () {
        if (optionsPanel.classList.contains('open')) {
            closeOptions();
        } else {
            openOptions();
        }
    });
    closeOptionsButton.addEventListener('click', closeOptions);
    optionsBackdrop.addEventListener('click', closeOptions);

    getLinkButton.addEventListener('click', openShareModal);
    closeShareButton.addEventListener('click', function () {
        closeShareModal(true);
    });
    shareModal.addEventListener('click', function (event) {
        if (event.target === shareModal) {
            closeShareModal(true);
        }
    });
    shareLinkInput.addEventListener('focus', function () {
        shareLinkInput.select();
    });

    readerModeButton.addEventListener('click', function () {
        setReaderMode(true);
    });
    readerExitButton.addEventListener('click', function () {
        setReaderMode(false);
    });

    newTabButton.addEventListener('click', openNewTabPreview);
    html2pdfButton.addEventListener('click', exportHtml2pdf);
    weasyprintButton.addEventListener('click', exportBackend);

    splitter.addEventListener('pointerdown', startSplitDrag);
    splitter.addEventListener('pointermove', moveSplitDrag);
    splitter.addEventListener('pointerup', endSplitDrag);
    splitter.addEventListener('pointercancel', endSplitDrag);
    splitter.addEventListener('dblclick', function () {
        splitRatio = 0.5;
        applySplitRatio(splitRatio);
        saveSplitRatio(splitRatio);
    });
    splitter.addEventListener('keydown', handleSplitterKeydown);
    window.addEventListener('resize', function () {
        applySplitRatio(splitRatio);
    });

    // Esc 依次关闭弹窗、选项面板与阅读模式
    document.addEventListener('keydown', function (event) {
        if (event.key !== 'Escape') {
            return;
        }
        if (!shareModal.hidden) {
            closeShareModal(true);
            return;
        }
        if (optionsPanel.classList.contains('open')) {
            closeOptions();
            return;
        }
        if (document.body.classList.contains('reader-mode')) {
            setReaderMode(false);
        }
    });

    // 语言切换后刷新选项说明，未修改的示例文档切换为对应语言
    document.addEventListener('i18n:change', function () {
        renderOptionsList();
        if (isSample) {
            loadSample(I18n.getLang());
        }
    });

    // 初始化选项、分隔比例、面板与内容
    optionDefs = buildOptionDefs();
    createConverter();
    renderOptionsList();
    splitRatio = loadSplitRatio();
    applySplitRatio(splitRatio);
    initContent();
})();
