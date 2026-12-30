/**
 * @Description:
 * @Author: bajins www.bajins.com
 * @File: index.js
 * @Version: 1.0.0
 * @Time: 2019/9/12 11:29
 * @Project: tool-gin
 * @Package:
 * @Software: GoLand
 */
import log from './utils/log.js';
import util from './utils/util.js';
import http from "./utils/http.js";
import array from "./utils/array.js";
import string from "./utils/string.js";

const I18n = window.I18n;

/**
 * 获取当前语言的翻译文案。
 *
 * @param key 翻译 key
 * @param params 可选的占位参数
 */
function t(key, params) {
    return I18n.t(key, params);
}


/**
 * 转义 HTML 特殊字符，避免把用户输入直接拼入弹窗造成 XSS。
 *
 * @param value 待转义的值，会先转换为字符串
 * @returns {string} 转义后的 HTML 安全字符串
 */
function escapeHtml(value) {
    return String(value == null ? "" : value)
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
}


/**
 * 同步用户名输入框的占位文案：Charles 显示输入提示，其余公司显示默认用户名。
 */
function syncUsernamePlaceholder() {
    const placeholder = $("#company").val() === "charles" ? t("index.usernamePlaceholder") : "defaultUser";
    $("#username").attr("placeholder", placeholder);
}


/**
 * 统一展示 Ajax 失败信息
 * Moba 分支使用 responseType=BLOB，非 2xx 时 xhr.response 为 Blob，需用 FileReader 读取其中的 JSON 消息
 *
 * @param xhr XMLHttpRequest 对象
 * @param fallbackKey 无法解析服务端消息时显示的兜底文案 key
 */
function showAjaxError(xhr, fallbackKey) {
    const fallback = t(fallbackKey);
    const show = (msg) => layer.msg(msg || fallback, {icon: 5});
    const response = xhr.response;
    if (response instanceof Blob) {
        const reader = new FileReader();
        reader.onload = () => {
            try {
                show(JSON.parse(reader.result).message);
            } catch (e) {
                show(fallback);
            }
        };
        reader.readAsText(response, 'UTF-8');
        return;
    }
    show((xhr.responseJSON && xhr.responseJSON.message) || fallback);
}


/**
 * 监听窗口变化
 */
$(function () {
    $.ajax({
        url: "/SystemInfo",
        type: "POST",
        dataType: "json",
        success: function (result) {
            $(".version").text(result.data.Version);
        }
    })
    window.onload = function () {

    }
    window.onresize = function () {

    }
})


// ==================================  获取Netsarang激活key  ===================================

/**
 * 重置首页表单字段与选项，按公司切换可见字段
 */
window.selectCompany = function selectCompany() {
    let company = $("#company").val();
    const isMobatek = company === "mobatek";
    const isCharles = company === "charles";
    // 按公司切换表单字段：MobaXterm 展示版本、授权类型、用户名、用户数，Charles 仅展示用户名
    $("#version-group").prop("hidden", isMobatek || isCharles);
    $("#moba-version-group, #license-type-group, #user-num-group").prop("hidden", !isMobatek);
    $("#username-group").prop("hidden", !(isMobatek || isCharles));

    if (company == "netsarang") {
        //为Select追加一个Option(下拉项)
        $("#app").empty().append(`<option value="Xmanager">Xmanager Power Suite</option>
<option value="Xshell">Xshell</option>
<option value="Xlpd">Xlpd</option>
<option value="Xftp">Xftp</option>
<option value="Xshell Plus" selected>Xshell Plus</option>`);
        $("#version-label").text(t("index.version"));
        $("#version").empty().append(`<option value="7" selected>7</option>
<option value="6">6</option>
<option value="5">5</option>
<option value="4">4</option>
<option value="3">3</option>
<option value="2">2</option>`);
        $("#netSarangDownloadBtn").show();
    } else if (isMobatek) {
        $("#app").empty();
        //为Select追加一个Option(下拉项)
        $("#app").append('<option value="MobaXterm" selected>MobaXterm</option>');
        // 版本号改为可编辑文本输入，不再填充固定版本下拉列表
        if ($("#username").val() === "") {
            $("#username").val("defaultUser");
        }
        $("#netSarangDownloadBtn").hide();
    } else if (company == "torchsoft") {
        //为Select追加一个Option(下拉项)
        $("#app").empty().append('<option value="Registry Workshop" selected>Registry Workshop</option>');

        $("#version-label").text(t("index.licenseCount"));
        $("#version").empty().append(`<option value="10">10</option>
<option value="9">9</option>
<option value="8">8</option>
<option value="7">7</option>
<option value="6">6</option>
<option value="4">4</option>
<option value="3">3</option>
<option value="2">2</option>
<option value="1" selected>1</option>`);
        $("#netSarangDownloadBtn").hide();
    } else if (isCharles) {
        $("#app").empty().append('<option value="Charles" selected>Charles</option>');
        // 首次切到 Charles 时清空默认用户名，提示用户输入自己的用户名
        if ($("#username").val() === "defaultUser") {
            $("#username").val("");
        }
        $("#netSarangDownloadBtn").hide();
    }
    syncUsernamePlaceholder();
}

/**
 * 获取激活码
 *
 * ECMAScript6使用全局变量配置页面绑定事件
 *
 */
window.getKey = function getKey() {
    let company = $("#company").val();
    let app = $("#app").val();
    if (company == "mobatek") {
        let username = $("#username").val();
        let version = $("#moba-version").val();
        let licenseType = $("#license-type").val();
        let userNum = $("#user-num").val();
        if (!username) {
            layer.msg(t("index.usernameRequired"), {icon: 5});
            return;
        }
        if (!/^[a-zA-Z]+$/.test(username)) {
            layer.msg(t("index.usernameInvalid"), {icon: 5});
            return;
        }
        if (!version) {
            layer.msg(t("index.versionRequired"), {icon: 5});
            return;
        }
        if (!/^[1-9]\d*(\.\d)?$/.test(version)) {
            layer.msg(t("index.versionInvalid"), {icon: 5});
            return;
        }
        if (!/^[1-9]\d*$/.test(userNum)) {
            layer.msg(t("index.userNumInvalid"), {icon: 5});
            return;
        }
        http.ajax({
            url: "/getKey",
            method: http.METHOD.POST,
            data: {
                company: company,
                app: app,
                version: version,
                licenseType: licenseType,
                username: username,
                userNum: userNum
            },
            responseType: http.RESPONSE_TYPE.BLOB,
            success: (result, status, xhr) => {
                log.info(result);
            },
            error: (xhr, status, error) => {
                showAjaxError(xhr, "index.keyFailed");
            }
        });
        return;
    }

    let params = {company: company, app: app, version: $("#version").val()};
    if (company == "charles") {
        let username = $("#username").val();
        if (!username) {
            layer.msg(t("index.usernameRequired"), {icon: 5});
            return;
        }
        params = {company: company, username: username};
    }
    $.ajax({
        url: "/getKey",
        type: "POST",
        data: params,
        contentType: "application/x-www-form-urlencoded; charset=UTF-8",
        dataType: "json",
        success: function (result) {
            let appName = $("#app").find("option:selected").text();
            log.info(JSON.stringify(result));
            if (result.code == 200) {
                let data = result.data || {};
                let html = `<div style='padding:5%;'><p><b>${t('index.popupProduct')}</b>${appName}</p><hr />`;
                if (company == "charles") {
                    // 服务端未回传用户名时回填本次提交的用户名用于展示
                    if (!data.username) {
                        data.username = params.username;
                    }
                    html = `${html}<p><b>${t('index.popupUsername')}</b>${escapeHtml(data.username)}</p><hr />`;
                } else if (company == "torchsoft") {
                    html = `${html}<p><b>${t('index.popupLicenseCount')}</b>${params.version}</p><hr />`;
                } else {
                    html = `${html}<p><b>${t('index.popupVersion')}</b>${params.version}</p><hr />`;
                }
                html = `${html}<p><b>${t('index.popupKey')}</b>
                            <pre style='background: black;color:#66FF66;padding:5%;'>${data.key}</pre>
                        </p><hr /></div>`;

                //自定页
                layer.open({
                    // 在默认状态下，layer是宽高都自适应的，但当你只想定义宽度时，你可以area: '500px'，高度仍然是自适应的。
                    // 当你宽高都要定义时，你可以area: ['500px', '300px']
                    //area: [keyAreaWidthWidth],
                    type: 1,
                    icon: 1,
                    // 样式类名,目前layer内置的skin有：layui-layer-lan、layui-layer-molv
                    skin: 'layui-layer-lan',
                    // 关闭按钮
                    closeBtn: 1,
                    anim: 2,
                    // 点击遮罩是否关闭弹窗
                    shadeClose: false,
                    title: false,
                    content: html
                });
            } else {
                //提示层
                layer.msg(result.message, {icon: 5});
            }
        },
        error: (xhr) => showAjaxError(xhr, "index.keyFailed")
    })
}

// =======================================  下载弹窗  ======================================

/**
 * 以弹窗展示下载地址，链接转义后渲染
 *
 * @param appName 产品名称，用于弹窗标题文案
 * @param url 下载地址
 */
function showDownloadUrlPopup(appName, url) {
    const safeUrl = escapeHtml(url);
    const html = `<div style='padding:5%;text-align:center;word-wrap:break-word;'>
                    <p><b>${escapeHtml(t('index.popupDownloadUrl', {app: appName}))}</b></p>
                    <p><a href='${safeUrl}' target='_blank' rel='noopener'>${safeUrl}</a></p>
                </div>`;
    //自定页
    layer.open({
        type: 1,
        icon: 1,
        // 样式类名,目前layer内置的skin有：layui-layer-lan、layui-layer-molv
        skin: 'layui-layer-lan',
        // 关闭按钮
        closeBtn: 1,
        anim: 2,
        // 点击遮罩是否关闭弹窗
        shadeClose: false,
        title: false,
        content: html
    });
}

// =======================================  下载Netsarang  ======================================

window.netSarangDownload = function netSarangDownload() {
    let company = $("#company").val();
    if (company != "netsarang") {
        //提示层
        layer.msg(t("index.latestOnly"), {icon: 5});
        return;
    }
    let app = $("#app").val();
    let version = $("#version").val();
    if (version != "latest") {
        //提示层
        layer.msg(t("index.latestOnly"), {icon: 5});
        return;
    }
    //加载层,0代表加载的风格，支持0-2,0.5透明度的白色背景
    let index = layer.load(0, {shade: [0.5, '#fff']});
    $.ajax({
        url: "/getXshellUrl",
        type: "POST",
        data: {app: app, version: version},
        contentType: "application/x-www-form-urlencoded; charset=UTF-8",
        dataType: "json",
        success: function (result) {
            layer.close(index);
            let appName = $("#app").find("option:selected").text();
            if (result.code == 200) {
                showDownloadUrlPopup(appName, result.data.url);
            } else {
                //提示层
                layer.msg(result.message, {icon: 5});
            }
        },
        error: (xhr) => {
            layer.close(index);
            showAjaxError(xhr, "index.downloadFailed");
        }
    })
}

// =======================================  下载Navicat  ======================================

/**
 * 获取 Navicat 下载地址并以弹窗展示，避免跳转新窗口
 */
window.navicatDownload = function navicatDownload() {
    //加载层,0代表加载的风格，支持0-2,0.5透明度的白色背景
    let index = layer.load(0, {shade: [0.5, '#fff']});
    $.ajax({
        url: "/navicat",
        type: "GET",
        dataType: "json",
        success: function (result) {
            layer.close(index);
            if (result.code == 200) {
                showDownloadUrlPopup("Navicat", result.data.url);
            } else {
                //提示层
                layer.msg(result.message, {icon: 5});
            }
        },
        error: (xhr) => {
            layer.close(index);
            showAjaxError(xhr, "index.downloadFailed");
        }
    })
}

// ====================================  格式化NGINX配置  ========================================


/**
 * 设置美化代码方式
 *
 * @return
 */
window.beautificationClick = function beautificationClick(event) {
    let value = $(event).val();
    if ("online" == value) {
        $("#indent-way").hide();
    } else if ("offline" == value) {
        $("#indent-way").show()
    }
}


/***
 * 设置缩进选中
 *
 * @return
 */
window.indentWayButton = function indentWayButton(event) {
    // 先去掉选中的
    $(".pure-button-active").removeClass('pure-button-active');
    //每次点击的时候，将当前的元素切换active样式
    $(event).addClass('pure-button-active');
}

/**
 * 点击美化按钮
 *
 * @return
 */
window.beautifyCode = function beautifyCode() {
    let beautification = $("input[name='beautification']:checked").val();
    let code = $("#text-code").val();
    if (util.isEmpty(code)) {
        layer.msg(t("nginx.enterCode"));
        return;
    }
    if ("online" == beautification) {
        onlineBeautifier(code);
    } else if ("offline" == beautification) {
        let indentation = $(".pure-button-active").attr("id");
        if (util.isEmpty(indentation)) {
            layer.msg(t("nginx.selectIndent"));
            return;
        }
        let indentCode = $("#indent-code").val();
        if ("space" == indentCode) {
            indentCode = "    ";
        } else if ("tab" == indentCode) {
            indentCode = "\t";
        }
        activateBeautifierListener(code, indentCode, indentation);
    }

}

/**
 * online美化Nginx配置
 *
 * @return
 */
function onlineBeautifier(code) {
    $.ajax({
        url: "/nginx-format",
        type: "POST",
        data: {code: code},
        contentType: "application/x-www-form-urlencoded; charset=UTF-8",
        dataType: "json",
        success: function (result) {

            if (result.code == 200) {
                beautifySuccess(result.data.contents);
            } else {
                //提示层
                layer.msg(result.message, {icon: 5});
            }
        },
        error: (xhr) => showAjaxError(xhr, "nginx.formatFailed")
    })
}


/**
 * offline美化代码
 *
 * @param contents 配置代码
 * @param indentCode 缩进的代码
 * @param indentation 缩进方式
 *            indentWay1 按`server{\n`方式缩进(左花括号之后有一个空行)
 *            indentWay2 按`server{`方式缩进(左花括号之后无空行)
 *            indentWay3 按`server\n{`方式缩进（左花括号在新行中）
 * @return
 */
function activateBeautifierListener(contents, indentCode, indentation) {
    // 缩进代码
    INDENTATION = indentCode;
    // 缩进方式
    if (util.isEmpty(contents)) {
        layer.msg(t("nginx.enterCode"));
        return;
    }
    modifyOptions({INDENTATION});
    // 将文件拆分为行，清理空格
    let cleanLines = clean_lines(contents);

    // 加入左括号（如果用户希望如此）默认为true
    let trailingBlankLines;
    if ("indentWay1" == indentation) {
        trailingBlankLines = true;
        modifyOptions({trailingBlankLines});
        cleanLines = join_opening_bracket(cleanLines);
    }
    // 加入左括号并且不要换行
    else if ("indentWay2" == indentation) {
        trailingBlankLines = false;
        modifyOptions({trailingBlankLines});
        cleanLines = join_opening_bracket(cleanLines);
    }
    // 执行最后的缩进
    cleanLines = array.trimSpace(perform_indentation(cleanLines, indentCode));

    // 将所有线条组合在一起
    let outputContents = cleanLines.join("\n");

    if ("indentWay2" == indentation) {
        outputContents = string.replaceBlank(outputContents);
    }
    // console.log(outputContents)
    // 将所有内容保存到文件中。
    // $("#text-code").val(outputContents);
    beautifySuccess(outputContents);
}


/**
 * 最后美化完成输出
 *
 * @return
 */
function beautifySuccess(contents) {
    let html = "<pre style='max-height: calc(93vh);background: black;color: #66FF66;margin: 0px;padding:" +
        " 10px;'>" + contents + "</pre>";
    //自定页
    layer.open({
        type: 1,
        icon: 1,
        skin: 'layui-layer-lan', //样式类名,目前layer内置的skin有：layui-layer-lan、layui-layer-molv
        closeBtn: 1, //关闭按钮
        anim: 2,
        shadeClose: true, //开启遮罩关闭
        title: false,
        content: html
    });
}

// 语言切换后刷新当前公司对应的版本/许可证数量标签与用户名占位文案
document.addEventListener('i18n:change', function () {
    const company = $("#company").val();
    if (!company) {
        return;
    }
    $("#version-label").text(company === "torchsoft" ? t("index.licenseCount") : t("index.version"));
    syncUsernamePlaceholder();
});
