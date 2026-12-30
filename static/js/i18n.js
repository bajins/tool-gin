/**
 * i18n.js 提供全站中英文切换与文案翻译。
 *
 * 语言判定优先级：localStorage 已存值 > URL 参数 lang > 浏览器语言 > 中文。
 * 页面通过 data-i18n* 属性声明静态文案，脚本通过 I18n.t(key, params) 获取动态文案，
 * 语言切换后派发 i18n:change 事件供页面重绘动态内容。
 */
(function (global) {
    'use strict';

    var STORAGE_KEY = 'tool-gin:lang';

    var messages = {
        zh: {
            'common.switchToEn': 'English',
            'common.switchToZh': '中文',
            'common.switchToEnLabel': '切换到英文',
            'common.switchToZhLabel': '切换到中文',
            'common.footerLicense': '本站使用 <a href="https://www.purecss.cn" target="_blank" rel="noopener">Pure</a> v3.1.0 构建',
            'common.footerCopyright': '本网页所有代码版权归 <a href="https://www.bajins.com" target="_blank" rel="noopener">bajins.com</a> 所有。',
            'common.ieUnsupported': '不支持 IE，请使用其他浏览器',

            'index.title': 'Shell激活',
            'index.description': '本网页提供Xshell和Xftp激活秘钥',
            'index.footerLicense': '本站使用 <a href="https://github.com/pure-css/pure" target="_blank" rel="noopener">Pure</a> v3.1.0 构建',
            'index.h1': 'Xshell / Xftp 激活下载',
            'index.h2': '支持Xshell、Xftp、Xshell Plus、Xmanager Power Suite各版本激活下载',
            'index.nav.nginx': 'nginx-format',
            'index.nav.navicat': 'navicat',
            'index.nav.html2pdf': 'HTML to PDF',
            'index.nav.ocr': 'OCR 文字识别',
            'index.nav.markdown': 'Markdown 编辑器',
            'index.officialSites': '官方网址：',
            'index.note': '注意：',
            'index.uninstallWarning': '安装新版本之前请把老版本先卸载！！！',
            'index.blockUpgrade1': '屏蔽版本升级方式一：',
            'index.blockUpgrade2': '屏蔽版本升级方式二：',
            'index.regIniTip': '把以下几行保存到文件<code>reg.ini</code>，然后在cmd中执行<code>REGINI reg.ini</code>',
            'index.company': '公司:',
            'index.product': '产品:',
            'index.version': '版本:',
            'index.licenseCount': '许可证数量:',
            'index.getKey': '点击获取秘钥',
            'index.getDownload': '点击获取下载链接',
            'index.keyFailed': '获取key失败',
            'index.downloadFailed': '获取下载地址失败',
            'index.latestOnly': '只提供NetSarang的产品最新版本下载',
            'index.popupProduct': '产品：',
            'index.popupLicenseCount': '许可证数量：',
            'index.popupVersion': '版本：',
            'index.popupKey': 'key：',
            'index.popupDownloadUrl': '{app} 下载地址：',
            'index.extracting': '正在获取，请稍候…',
            'index.licenseType': '授权类型:',
            'index.licenseProfessional': '专业版',
            'index.licenseEducational': '教育版',
            'index.licensePersonal': '个人版',
            'index.username': '用户名:',
            'index.usernamePlaceholder': '输入用户名',
            'index.userNum': '用户数:',
            'index.popupUsername': '用户名：',
            'index.usernameRequired': '请填写用户名',
            'index.usernameInvalid': '用户名只能使用字母',
            'index.versionRequired': '请填写版本号',
            'index.versionInvalid': '版本号格式不正确',
            'index.userNumInvalid': '用户数必须是不小于 1 的整数',

            'nginx.title': 'NGINX配置格式化',
            'nginx.description': '本网页提供开发相关工具',
            'nginx.h1': 'NGINX配置格式化',
            'nginx.h2': '支持NGINX的配置格式化',
            'nginx.online': '在线',
            'nginx.offline': '离线',
            'nginx.format': '格式化',
            'nginx.indentValue': '缩进值:',
            'nginx.indentStyle': '缩进方式:',
            'nginx.space': '空格',
            'nginx.configCode': '配置代码:',
            'nginx.enterCode': '请输入配置代码！',
            'nginx.selectIndent': '请选择缩进方式！',
            'nginx.formatFailed': '格式化失败',

            'html2pdf.title': 'HTML to PDF 转换器',
            'html2pdf.description': '将 HTML 文件转换为 PDF 文档',
            'html2pdf.h1': 'HTML to PDF 转换器',
            'html2pdf.h2': '上传 HTML 文件，按需设置纸张、方向与边距后生成 PDF',
            'html2pdf.chooseFile': '1. 选择 HTML 文件:',
            'html2pdf.pageSettings': '2. 设置 PDF 页面参数:',
            'html2pdf.pageSize': '页面大小:',
            'html2pdf.orientation': '方向:',
            'html2pdf.portrait': '纵向 (Portrait)',
            'html2pdf.landscape': '横向 (Landscape)',
            'html2pdf.marginTop': '上边距 (mm):',
            'html2pdf.marginBottom': '下边距 (mm):',
            'html2pdf.marginLeft': '左边距 (mm):',
            'html2pdf.marginRight': '右边距 (mm):',
            'html2pdf.engine': '3. 转换引擎:',
            'html2pdf.recommended': '(推荐)',
            'html2pdf.submit': '上传并转换',
            'html2pdf.converting': '转换中…',
            'html2pdf.error.failed': '转换失败',
            'html2pdf.error.network': '网络错误，请稍后重试',

            'ocr.title': 'OCR 文字识别',
            'ocr.description': '上传图片，识别其中的中英文文字并标注位置',
            'ocr.h1': 'OCR 文字识别',
            'ocr.h2': '支持 PaddleOCR 通用文字识别与 DdddOCR 验证码识别、文本区域检测',
            'ocr.engine': '1. 识别引擎:',
            'ocr.engine.paddle': 'PaddleOCR 通用文字识别',
            'ocr.engine.ddddocrCaptcha': 'DdddOCR 验证码识别',
            'ocr.engine.ddddocrDetect': 'DdddOCR 文本区域检测',
            'ocr.image': '2. 选择或粘贴图片:',
            'ocr.imageHint': '支持 JPG、PNG、BMP、WEBP 格式，最大 20MB；可直接按 Ctrl+V 粘贴剪贴板图片',
            'ocr.paste': '粘贴图片',
            'ocr.replace': '更换图片',
            'ocr.remove': '移除图片',
            'ocr.chooseImage': '选择图片',
            'ocr.dropTitle': '点击选择图片，或拖拽图片到此处',
            'ocr.submit': '开始识别',
            'ocr.submitting': '识别中…',
            'ocr.previewAlt': '待识别图片预览',
            'ocr.resultTitle': '识别结果',
            'ocr.resultPlaceholder': '选择或粘贴图片并点击「开始识别」，识别结果将显示在这里',
            'ocr.copy': '复制文本',
            'ocr.resultLabel': '识别结果:',
            'ocr.itemDetails': '文本块明细',
            'ocr.error.default': '识别失败，请稍后重试',
            'ocr.item.region': '（文本区域）',
            'ocr.item.score': '置信度 {score}',
            'ocr.empty.noDetails': '无文本块明细',
            'ocr.empty.noText': '未识别到文字',
            'ocr.status.detected': '识别成功，共检测到 {count} 个文本区域',
            'ocr.status.blocks': '识别成功，共识别出 {count} 个文本块',
            'ocr.status.success': '识别成功',
            'ocr.status.noText': '识别成功，未识别到文字',
            'ocr.source.selected': '已选择图片',
            'ocr.source.pasted': '已粘贴图片',
            'ocr.source.dropped': '已拖入图片',
            'ocr.source.clipboard': 'clipboard',
            'ocr.error.notImage': '请选择图片文件',
            'ocr.error.pasteUnsupported': '当前环境不支持读取剪贴板（需 HTTPS 或 localhost），请使用 Ctrl+V 粘贴图片',
            'ocr.error.clipboardEmpty': '剪贴板中没有图片',
            'ocr.error.clipboardPermission': '没有读取剪贴板的权限，请允许后重试，或使用 Ctrl+V 粘贴图片',
            'ocr.error.clipboardFailed': '读取剪贴板失败，请使用 Ctrl+V 粘贴图片',
            'ocr.error.chooseImage': '请选择或粘贴要识别的图片',
            'ocr.error.http': '识别失败（HTTP {status}）',
            'ocr.error.badResponse': '服务端返回数据格式错误',
            'ocr.error.failed': '识别失败',
            'ocr.error.network': '网络请求失败，请稍后重试',
            'ocr.copy.empty': '没有可复制的文本',
            'ocr.copy.success': '已复制',
            'ocr.copy.failed': '复制失败，请手动复制',

            'markdown.title': 'Markdown 编辑器',
            'markdown.description': '在线 Markdown 实时预览与 PDF 导出编辑器',
            'markdown.subtitle': '实时编辑与预览 Markdown，支持导出 PDF 与新标签页阅读',
            'markdown.toggleOptions': '选项',
            'markdown.getLink': '获取链接',
            'markdown.readerMode': '阅读模式',
            'markdown.exitReader': '退出阅读模式',
            'markdown.newTab': '新标签页预览',
            'markdown.html2pdf': '本地生成PDF',
            'markdown.html2pdfTitle': '在浏览器本地生成 PDF',
            'markdown.weasyprint': '在线生成PDF',
            'markdown.weasyprintTitle': '使用后端在线生成 PDF',
            'markdown.editorLabel': 'Markdown 源码',
            'markdown.previewLabel': '预览',
            'markdown.splitter': '调整编辑区与预览区宽度',
            'markdown.optionsTitle': 'Showdown 选项',
            'markdown.closeOptions': '关闭选项',
            'markdown.shareTitle': '分享链接',
            'markdown.shareNote': '链接长度限制约 1000 字符',
            'markdown.close': '关闭',
            'markdown.error.html2pdf': '本地 PDF 生成失败',
            'markdown.error.backend': '在线 PDF 生成失败',
            'markdown.error.backendNetwork': '在线 PDF 生成请求失败，请稍后重试',
            'markdown.error.loadSample': '加载示例文档失败',
            'markdown.error.popupBlocked': '新标签页被浏览器拦截，请允许弹出窗口后重试',
            'markdown.toast.copied': '已复制分享链接',

            'options.omitExtraWLInCodeBlocks': '去掉代码块末尾多余的换行',
            'options.noHeaderId': '不自动生成标题 id',
            'options.prefixHeaderId': '为标题 id 添加前缀',
            'options.rawPrefixHeaderId': '前缀不经过 slug 处理',
            'options.ghCompatibleHeaderId': '使用 GitHub 兼容的标题 id',
            'options.rawHeaderId': '标题 id 原始生成',
            'options.headerLevelStart': '起始标题级别',
            'options.parseImgDimensions': '解析图片宽高',
            'options.simplifiedAutoLink': '简化自动链接',
            'options.excludeTrailingPunctuationFromURLs': '链接排除末尾标点',
            'options.literalMidWordUnderscores': '单词中间的星号/下划线按字面处理',
            'options.literalMidWordAsterisks': '单词中间的星号按字面处理',
            'options.strikethrough': '启用删除线',
            'options.tables': '启用表格',
            'options.tablesHeaderId': '为表格表头生成 id',
            'options.ghCodeBlocks': '启用 GitHub 风格代码块',
            'options.tasklists': '启用任务列表',
            'options.smoothLivePreview': '平滑实时预览',
            'options.smartIndentationFix': '智能修正缩进',
            'options.disableForced4SpacesIndentedSublists': '禁用 4 空格强制子列表',
            'options.simpleLineBreaks': '单换行即换行',
            'options.requireSpaceBeforeHeadingText': '标题 # 后必须空格',
            'options.ghMentions': '启用 GitHub @提及',
            'options.ghMentionsLink': '@提及链接地址',
            'options.encodeEmails': '编码邮箱地址',
            'options.openLinksInNewWindow': '链接在新窗口打开',
            'options.backslashEscapesHTMLTags': '反斜杠转义 HTML 标签',
            'options.emoji': '启用 Emoji',
            'options.underline': '启用下划线',
            'options.ellipsis': '启用省略号转换',
            'options.completeHTMLDocument': '生成完整 HTML 文档',
            'options.metadata': '解析元数据',
            'options.splitAdjacentBlockquotes': '拆分相邻引用块'
        },
        en: {
            'common.switchToEn': 'English',
            'common.switchToZh': '中文',
            'common.switchToEnLabel': 'Switch to English',
            'common.switchToZhLabel': 'Switch to Chinese',
            'common.footerLicense': 'This site is built with <a href="https://www.purecss.cn" target="_blank" rel="noopener">Pure</a> v3.1.0',
            'common.footerCopyright': 'All code copyright belongs to <a href="https://www.bajins.com" target="_blank" rel="noopener">bajins.com</a>.',
            'common.ieUnsupported': 'Internet Explorer is not supported. Please use another browser',

            'index.title': 'Shell Activation',
            'index.description': 'Generate activation keys for Xshell and Xftp',
            'index.footerLicense': 'This site is built with <a href="https://github.com/pure-css/pure" target="_blank" rel="noopener">Pure</a> v3.1.0',
            'index.h1': 'Xshell / Xftp Activation & Download',
            'index.h2': 'Activation and download for Xshell, Xftp, Xshell Plus, and Xmanager Power Suite',
            'index.nav.nginx': 'nginx-format',
            'index.nav.navicat': 'navicat',
            'index.nav.html2pdf': 'HTML to PDF',
            'index.nav.ocr': 'OCR Text Recognition',
            'index.nav.markdown': 'Markdown Editor',
            'index.officialSites': 'Official websites:',
            'index.note': 'Note:',
            'index.uninstallWarning': 'Please uninstall the old version before installing the new version!',
            'index.blockUpgrade1': 'Method 1 to block version upgrades:',
            'index.blockUpgrade2': 'Method 2 to block version upgrades:',
            'index.regIniTip': 'Save the following lines to <code>reg.ini</code>, then run <code>REGINI reg.ini</code> in cmd',
            'index.company': 'Company:',
            'index.product': 'Product:',
            'index.version': 'Version:',
            'index.licenseCount': 'License count:',
            'index.getKey': 'Get Key',
            'index.getDownload': 'Get Download Link',
            'index.keyFailed': 'Failed to get key',
            'index.downloadFailed': 'Failed to get download URL',
            'index.latestOnly': 'Only the latest NetSarang product versions are available for download',
            'index.popupProduct': 'Product: ',
            'index.popupLicenseCount': 'License count: ',
            'index.popupVersion': 'Version: ',
            'index.popupKey': 'Key: ',
            'index.popupDownloadUrl': '{app} download URL: ',
            'index.extracting': 'Fetching, please wait…',
            'index.licenseType': 'License type:',
            'index.licenseProfessional': 'Professional',
            'index.licenseEducational': 'Educational',
            'index.licensePersonal': 'Personal',
            'index.username': 'Username:',
            'index.usernamePlaceholder': 'Enter a username',
            'index.userNum': 'Users:',
            'index.popupUsername': 'Username: ',
            'index.usernameRequired': 'Please enter a username',
            'index.usernameInvalid': 'Username can only contain letters',
            'index.versionRequired': 'Please enter a version',
            'index.versionInvalid': 'Invalid version format',
            'index.userNumInvalid': 'User count must be an integer greater than or equal to 1',

            'nginx.title': 'NGINX Config Formatter',
            'nginx.description': 'Format NGINX configuration files online',
            'nginx.h1': 'NGINX Config Formatter',
            'nginx.h2': 'Format NGINX configuration files',
            'nginx.online': 'Online',
            'nginx.offline': 'Offline',
            'nginx.format': 'Format',
            'nginx.indentValue': 'Indent:',
            'nginx.indentStyle': 'Brace style:',
            'nginx.space': 'Spaces',
            'nginx.configCode': 'Configuration:',
            'nginx.enterCode': 'Please enter the configuration!',
            'nginx.selectIndent': 'Please select a brace style!',
            'nginx.formatFailed': 'Formatting failed',

            'html2pdf.title': 'HTML to PDF Converter',
            'html2pdf.description': 'Convert HTML files to PDF documents',
            'html2pdf.h1': 'HTML to PDF Converter',
            'html2pdf.h2': 'Upload an HTML file and configure page size, orientation, and margins to generate a PDF',
            'html2pdf.chooseFile': '1. Choose HTML file:',
            'html2pdf.pageSettings': '2. PDF page settings:',
            'html2pdf.pageSize': 'Page size:',
            'html2pdf.orientation': 'Orientation:',
            'html2pdf.portrait': 'Portrait',
            'html2pdf.landscape': 'Landscape',
            'html2pdf.marginTop': 'Top margin (mm):',
            'html2pdf.marginBottom': 'Bottom margin (mm):',
            'html2pdf.marginLeft': 'Left margin (mm):',
            'html2pdf.marginRight': 'Right margin (mm):',
            'html2pdf.engine': '3. Conversion engine:',
            'html2pdf.recommended': '(Recommended)',
            'html2pdf.submit': 'Upload & Convert',
            'html2pdf.converting': 'Converting…',
            'html2pdf.error.failed': 'Conversion failed',
            'html2pdf.error.network': 'Network error, please try again later',

            'ocr.title': 'OCR Text Recognition',
            'ocr.description': 'Upload an image to recognize Chinese and English text and mark its location',
            'ocr.h1': 'OCR Text Recognition',
            'ocr.h2': 'Supports PaddleOCR general text recognition and DdddOCR captcha recognition and text region detection',
            'ocr.engine': '1. Recognition engine:',
            'ocr.engine.paddle': 'PaddleOCR General Text Recognition',
            'ocr.engine.ddddocrCaptcha': 'DdddOCR Captcha Recognition',
            'ocr.engine.ddddocrDetect': 'DdddOCR Text Region Detection',
            'ocr.image': '2. Choose or paste image:',
            'ocr.imageHint': 'Supports JPG, PNG, BMP, WEBP up to 20MB; press Ctrl+V to paste an image from the clipboard',
            'ocr.paste': 'Paste Image',
            'ocr.replace': 'Change Image',
            'ocr.remove': 'Remove Image',
            'ocr.chooseImage': 'Choose Image',
            'ocr.dropTitle': 'Click to choose an image, or drop one here',
            'ocr.submit': 'Start Recognition',
            'ocr.submitting': 'Recognizing…',
            'ocr.previewAlt': 'Image preview',
            'ocr.resultTitle': 'Recognition Result',
            'ocr.resultPlaceholder': 'Choose or paste an image and click "Start Recognition"; the result will appear here',
            'ocr.copy': 'Copy Text',
            'ocr.resultLabel': 'Result:',
            'ocr.itemDetails': 'Text Blocks',
            'ocr.error.default': 'Recognition failed, please try again later',
            'ocr.item.region': '(text region)',
            'ocr.item.score': 'Confidence {score}',
            'ocr.empty.noDetails': 'No text block details',
            'ocr.empty.noText': 'No text recognized',
            'ocr.status.detected': 'Recognized successfully, {count} text region(s) detected',
            'ocr.status.blocks': 'Recognized successfully, {count} text block(s) recognized',
            'ocr.status.success': 'Recognition successful',
            'ocr.status.noText': 'Recognition successful, no text recognized',
            'ocr.source.selected': 'Selected image',
            'ocr.source.pasted': 'Pasted image',
            'ocr.source.dropped': 'Dropped image',
            'ocr.source.clipboard': 'clipboard',
            'ocr.error.notImage': 'Please choose an image file',
            'ocr.error.pasteUnsupported': 'Reading the clipboard is not supported in this environment (requires HTTPS or localhost); press Ctrl+V to paste an image',
            'ocr.error.clipboardEmpty': 'No image in clipboard',
            'ocr.error.clipboardPermission': 'Clipboard permission denied; please allow it and retry, or press Ctrl+V to paste an image',
            'ocr.error.clipboardFailed': 'Failed to read the clipboard; press Ctrl+V to paste an image',
            'ocr.error.chooseImage': 'Please choose or paste an image to recognize',
            'ocr.error.http': 'Recognition failed (HTTP {status})',
            'ocr.error.badResponse': 'Invalid response from server',
            'ocr.error.failed': 'Recognition failed',
            'ocr.error.network': 'Network request failed, please try again later',
            'ocr.copy.empty': 'No text to copy',
            'ocr.copy.success': 'Copied',
            'ocr.copy.failed': 'Copy failed, please copy manually',

            'markdown.title': 'Markdown Editor',
            'markdown.description': 'Online Markdown live editor with PDF export',
            'markdown.subtitle': 'Edit and preview Markdown live, with PDF export and new-tab reading',
            'markdown.toggleOptions': 'Options',
            'markdown.getLink': 'Get Link',
            'markdown.readerMode': 'Reader Mode',
            'markdown.exitReader': 'Exit reader mode',
            'markdown.newTab': 'New Tab Preview',
            'markdown.html2pdf': 'Local PDF',
            'markdown.html2pdfTitle': 'Generate PDF locally in the browser',
            'markdown.weasyprint': 'Online PDF',
            'markdown.weasyprintTitle': 'Generate PDF online with the backend',
            'markdown.editorLabel': 'Markdown source',
            'markdown.previewLabel': 'Preview',
            'markdown.splitter': 'Resize editor and preview',
            'markdown.optionsTitle': 'Showdown Options',
            'markdown.closeOptions': 'Close options',
            'markdown.shareTitle': 'Share Link',
            'markdown.shareNote': 'Link length is limited to about 1000 characters',
            'markdown.close': 'Close',
            'markdown.error.html2pdf': 'Local PDF generation failed',
            'markdown.error.backend': 'Online PDF generation failed',
            'markdown.error.backendNetwork': 'Online PDF generation request failed, please try again later',
            'markdown.error.loadSample': 'Failed to load the sample document',
            'markdown.error.popupBlocked': 'The new tab was blocked by the browser. Please allow pop-ups and try again',
            'markdown.toast.copied': 'Share link copied',

            'options.omitExtraWLInCodeBlocks': 'Omit extra newline at the end of code blocks',
            'options.noHeaderId': 'Do not auto-generate heading ids',
            'options.prefixHeaderId': 'Add a prefix to heading ids',
            'options.rawPrefixHeaderId': 'Use prefix without slug processing',
            'options.ghCompatibleHeaderId': 'Use GitHub-compatible heading ids',
            'options.rawHeaderId': 'Generate raw heading ids',
            'options.headerLevelStart': 'Starting heading level',
            'options.parseImgDimensions': 'Parse image dimensions',
            'options.simplifiedAutoLink': 'Simplify auto links',
            'options.excludeTrailingPunctuationFromURLs': 'Exclude trailing punctuation from URLs',
            'options.literalMidWordUnderscores': 'Treat mid-word underscores literally',
            'options.literalMidWordAsterisks': 'Treat mid-word asterisks literally',
            'options.strikethrough': 'Enable strikethrough',
            'options.tables': 'Enable tables',
            'options.tablesHeaderId': 'Generate ids for table headers',
            'options.ghCodeBlocks': 'Enable GitHub-style code blocks',
            'options.tasklists': 'Enable task lists',
            'options.smoothLivePreview': 'Smooth live preview',
            'options.smartIndentationFix': 'Smart indentation fix',
            'options.disableForced4SpacesIndentedSublists': 'Disable forced 4-space indented sublists',
            'options.simpleLineBreaks': 'Treat single line breaks as breaks',
            'options.requireSpaceBeforeHeadingText': 'Require a space after heading #',
            'options.ghMentions': 'Enable GitHub mentions',
            'options.ghMentionsLink': 'Link template for GitHub mentions',
            'options.encodeEmails': 'Encode email addresses',
            'options.openLinksInNewWindow': 'Open links in a new window',
            'options.backslashEscapesHTMLTags': 'Escape HTML tags with backslash',
            'options.emoji': 'Enable emoji',
            'options.underline': 'Enable underline',
            'options.ellipsis': 'Enable ellipsis conversion',
            'options.completeHTMLDocument': 'Generate a complete HTML document',
            'options.metadata': 'Parse metadata',
            'options.splitAdjacentBlockquotes': 'Split adjacent blockquotes'
        }
    };

    var currentLang = '';
    var domReadyBound = false;

    /**
     * 规范化语言标记，仅接受以 zh 或 en 开头的值。
     * raw 为原始语言字符串；返回 "zh"、"en" 或空串。
     */
    function normalizeLang(raw) {
        var value = String(raw || '').trim().toLowerCase();
        if (!value) {
            return '';
        }
        if (value.indexOf('zh') === 0) {
            return 'zh';
        }
        if (value.indexOf('en') === 0) {
            return 'en';
        }
        return '';
    }

    /**
     * 读取 localStorage 中保存的语言，读取失败时返回空串。
     */
    function storedLang() {
        try {
            return normalizeLang(global.localStorage.getItem(STORAGE_KEY));
        } catch (e) {
            return '';
        }
    }

    /**
     * 保存当前语言到 localStorage，失败时忽略。
     * lang 为 "zh" 或 "en"。
     */
    function saveLang(lang) {
        try {
            global.localStorage.setItem(STORAGE_KEY, lang);
        } catch (e) {
            // 隐私模式或存储被禁用时不影响本次页面显示
        }
    }

    /**
     * 从 URL 查询参数中读取 lang。
     * 返回规范化后的语言或空串。
     */
    function queryLang() {
        try {
            var params = new URLSearchParams(global.location.search);
            return normalizeLang(params.get('lang'));
        } catch (e) {
            return '';
        }
    }

    /**
     * 解析当前界面语言。
     * 返回 "zh" 或 "en"。
     */
    function detectLang() {
        var stored = storedLang();
        if (stored) {
            return stored;
        }
        var fromQuery = queryLang();
        if (fromQuery) {
            saveLang(fromQuery);
            return fromQuery;
        }
        var navLang = (global.navigator && (global.navigator.language ||
            (global.navigator.languages && global.navigator.languages[0]))) || '';
        return normalizeLang(navLang) || 'zh';
    }

    /**
     * 确保当前语言已初始化。
     */
    function ensureLang() {
        if (!currentLang) {
            currentLang = detectLang();
        }
        return currentLang;
    }

    /**
     * 翻译指定 key。
     * key 为字典键名；params 为可选的替换参数对象；返回翻译后的文本。
     */
    function t(key, params) {
        var lang = ensureLang();
        var table = messages[lang] || messages.zh;
        var text = table.hasOwnProperty(key) ? table[key] : messages.zh[key];
        if (text === undefined) {
            return key;
        }
        if (params) {
            Object.keys(params).forEach(function (name) {
                text = text.replace(new RegExp('\\{' + name + '\\}', 'g'), String(params[name]));
            });
        }
        return text;
    }

    /**
     * 按属性约定翻译页面节点。
     * root 为待翻译的根节点，默认为 document。
     */
    function apply(root) {
        var scope = root || document;
        var textNodes = scope.querySelectorAll('[data-i18n]');
        for (var i = 0; i < textNodes.length; i++) {
            textNodes[i].textContent = t(textNodes[i].getAttribute('data-i18n'));
        }
        var htmlNodes = scope.querySelectorAll('[data-i18n-html]');
        for (var j = 0; j < htmlNodes.length; j++) {
            htmlNodes[j].innerHTML = t(htmlNodes[j].getAttribute('data-i18n-html'));
        }
        var attrRules = [
            ['data-i18n-placeholder', 'placeholder'],
            ['data-i18n-title', 'title'],
            ['data-i18n-aria-label', 'aria-label'],
            ['data-i18n-alt', 'alt'],
            ['data-i18n-content', 'content']
        ];
        attrRules.forEach(function (rule) {
            var nodes = scope.querySelectorAll('[' + rule[0] + ']');
            for (var k = 0; k < nodes.length; k++) {
                nodes[k].setAttribute(rule[1], t(nodes[k].getAttribute(rule[0])));
            }
        });
        document.documentElement.setAttribute('lang', ensureLang() === 'zh' ? 'zh-CN' : 'en');
    }

    /**
     * 渲染语言切换按钮，写入 [data-i18n-switch] 容器或页面 .header。
     */
    function renderSwitch() {
        var containers = document.querySelectorAll('[data-i18n-switch]');
        if (!containers.length) {
            var header = document.querySelector('.header');
            if (header) {
                var created = document.createElement('div');
                created.className = 'lang-switch';
                created.setAttribute('data-i18n-switch', '');
                header.appendChild(created);
                containers = [created];
            }
        }
        var next = ensureLang() === 'zh' ? 'en' : 'zh';
        var label = next === 'en' ? t('common.switchToEn') : t('common.switchToZh');
        var ariaLabel = next === 'en' ? t('common.switchToEnLabel') : t('common.switchToZhLabel');
        for (var i = 0; i < containers.length; i++) {
            containers[i].innerHTML = '';
            var button = document.createElement('button');
            button.type = 'button';
            button.className = 'pure-button lang-switch-button';
            button.textContent = label;
            button.setAttribute('aria-label', ariaLabel);
            button.addEventListener('click', function () {
                setLang(ensureLang() === 'zh' ? 'en' : 'zh');
            });
            containers[i].appendChild(button);
        }
    }

    /**
     * 同步原生表单隐藏域 input[name=lang] 的值。
     */
    function syncFormLang() {
        var inputs = document.querySelectorAll('input[name="lang"]');
        for (var i = 0; i < inputs.length; i++) {
            inputs[i].value = ensureLang();
        }
    }

    /**
     * 为 jQuery ajax 设置 X-Lang 请求头。
     */
    function setupJQuery() {
        if (global.jQuery && typeof global.jQuery.ajaxSetup === 'function') {
            global.jQuery.ajaxSetup({headers: {'X-Lang': ensureLang()}});
        }
    }

    /**
     * 应用当前语言并刷新页面状态。
     * dispatch 为 true 时派发 i18n:change 事件。
     */
    function refresh(dispatch) {
        apply();
        renderSwitch();
        syncFormLang();
        setupJQuery();
        if (dispatch) {
            document.dispatchEvent(new CustomEvent('i18n:change', {detail: {lang: currentLang}}));
        }
    }

    /**
     * 初始化国际化：判定语言并翻译页面。
     */
    function init() {
        ensureLang();
        refresh(false);
    }

    /**
     * 切换界面语言并持久化。
     * lang 为 "zh" 或 "en"。
     */
    function setLang(lang) {
        var next = normalizeLang(lang);
        if (!next) {
            return;
        }
        currentLang = next;
        saveLang(next);
        refresh(true);
    }

    /**
     * 返回当前界面语言。
     */
    function getLang() {
        return ensureLang();
    }

    global.I18n = {
        init: init,
        t: t,
        getLang: getLang,
        setLang: setLang
    };

    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', function () {
            if (!domReadyBound) {
                domReadyBound = true;
                init();
            }
        });
    } else {
        domReadyBound = true;
        init();
    }
})(window);
