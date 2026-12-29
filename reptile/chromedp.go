/**
 *
 * @Description:
 * @Author: https://www.bajins.com
 * @File: chromedp.go
 * @Version: 1.0.0
 * @Time: 2019/9/19 9:31
 * @Project: tool-gin
 * @Package:
 * @Software: GoLand
 */
package reptile

import (
	"context"
	"fmt"
	"log"
	"time"
	"tool-gin/utils"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// newUndetectedContext 创建带反检测配置的浏览器上下文（替代 chromedp-undetected）
//
// 使用 headless 模式启动，并隐藏 navigator.webdriver 等自动化特征；
// parent 为父上下文，用于取消浏览器会话。
func newUndetectedContext(parent context.Context) (context.Context, context.CancelFunc) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		// 移除 enable-automation 参数，避免 navigator.webdriver 暴露
		chromedp.Flag("enable-automation", false),
		// 关闭 Blink 的自动化控制特性
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		// 取消沙盒模式
		chromedp.NoSandbox,
		// 指定浏览器分辨率
		chromedp.WindowSize(1920, 1080),
		// 设置UA，防止有些页面识别headless模式
		chromedp.UserAgent(utils.UserAgent),
		chromedp.Flag("lang", "zh-CN"),
		chromedp.Flag("disable-application-cache", true), // 禁用应用缓存
		// 不加载图片, 提升速度
		chromedp.Flag("disable-images", true),
		chromedp.Flag("blink-settings", "imagesEnabled=false"),
	)
	ctx, cancelAllocator := chromedp.NewExecAllocator(parent, opts...)
	ctx, cancelContext := chromedp.NewContext(ctx, chromedp.WithLogf(log.Printf))
	return ctx, func() {
		cancelContext()
		cancelAllocator()
	}
}

// runInBrowser 创建反检测浏览器上下文，执行页面操作后读取表达式结果。
//
// parent 为父上下文，单次浏览器会话限制在其下 30 秒内；url 为目标页面地址；
// expr 为读取结果的 JavaScript 表达式；steps 为页面交互步骤。
func runInBrowser(parent context.Context, url, expr string, steps ...chromedp.Action[chromedp.Void]) (string, error) {
	// 整个浏览器会话限制在 30 秒内
	parent, cancelTimeout := context.WithTimeout(parent, 30*time.Second)
	defer cancelTimeout()
	ctx, cancel := newUndetectedContext(parent)
	defer cancel()

	// 监听并自动关闭 JavaScript 对话框
	startDialogHandler(ctx)

	err := chromedp.Do(ctx, append([]chromedp.Action[chromedp.Void]{
		// 注入反检测脚本，需在页面跳转前执行
		AntiDetectionHeadless(),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			// 禁用缓存
			_, err := cdp.Call(ctx, t, network.SetCacheDisabled,
				network.SetCacheDisabledParams{CacheDisabled: true})
			return err
		}),
		// 跳转页面
		chromedp.Navigate(url),
	}, steps...)...)
	if err != nil {
		return "", fmt.Errorf("浏览器操作失败: %w", err)
	}
	res, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
	if err != nil {
		return "", fmt.Errorf("获取结果失败: %w", err)
	}
	return res, nil
}

// startDialogHandler 自动接受页面弹出的 JavaScript 对话框
//
// ctx 浏览器上下文
func startDialogHandler(ctx context.Context) {
	dialogs := chromedp.Events(ctx, page.JavascriptDialogOpening)
	go func() {
		for ev, err := range dialogs {
			if err != nil {
				// 上下文结束时订阅随之结束，属正常退出
				if ctx.Err() == nil {
					log.Println("监听对话框事件失败:", err)
				}
				return
			}
			log.Printf("Alert 检测到: %s", ev.Message)
			// 自动点击“确定”关闭弹窗
			if _, err := chromedp.Call(ctx, page.HandleJavaScriptDialog,
				page.HandleJavaScriptDialogParams{Accept: true}); err != nil {
				log.Println("处理对话框失败:", err)
			}
		}
	}()
}

// logAction 返回一个仅打印日志的浏览器动作
//
// msg 日志内容
func logAction(msg string) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(context.Context, *chromedp.Target) error {
		log.Println(msg)
		return nil
	})
}

// see: https://intoli.com/blog/not-possible-to-block-chrome-headless/
const script = `(function(w, n, wn) {
	console.log(navigator.webdriver);

	// Pass the Webdriver Test.
	// chrome 为undefined，Firefox 为false
	//Object.defineProperty(n, 'webdriver', {
	//	get: () => undefined,
	//});
	// 通过原型删除该属性
	delete navigator.__proto__.webdriver;
	console.log(navigator.webdriver);

	// Pass the Plugins Length Test.
	// Overwrite the plugins property to use a custom getter.
	Object.defineProperty(n, 'plugins', {
	// This just needs to have length > 0 for the current test,
	// but we could mock the plugins too if necessary.
	get: () =>[
			{filename:'internal-pdf-viewer'},
			{filename:'adsfkjlkjhalkh'},
			{filename:'internal-nacl-plugin'}
		],
	});

	// Pass the Languages Test.
	// Overwrite the plugins property to use a custom getter.
	Object.defineProperty(n, 'languages', {
	get: () => ['zh-CN', 'en'],
	});

	// store the existing descriptor
	const elementDescriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight');

	// redefine the property with a patched descriptor
	Object.defineProperty(HTMLDivElement.prototype, 'offsetHeight', {
	  ...elementDescriptor,
	  get: function() {
		if (this.id === 'modernizr') {
			return 1;
		}
		return elementDescriptor.get.apply(this);
	  },
	});

	['height', 'width'].forEach(property => {
	  // store the existing descriptor
	  const imageDescriptor = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, property);

	  // redefine the property with a patched descriptor
	  Object.defineProperty(HTMLImageElement.prototype, property, {
		...imageDescriptor,
		get: function() {
		  // return an arbitrary non-zero dimension if the image failed to load
		  if (this.complete && this.naturalHeight == 0) {
			return 20;
		  }
		  // otherwise, return the actual dimension
		  return imageDescriptor.get.apply(this);
		},
	  });
	});

	// Pass the Chrome Test.
	// We can mock this in as much depth as we need for the test.
	w.chrome = {
		runtime: {},
	};
	window.navigator.chrome = {
	  	runtime: {},
	};

	// Pass the Permissions Test.
	const originalQuery = wn.permissions.query;
	return wn.permissions.query = (parameters) => (
	parameters.name === 'notifications' ?
	  Promise.resolve({ state: Notification.permission }) :
	  originalQuery(parameters)
	);

})(window, navigator, window.navigator);`

// AntiDetectionHeadless 注入反检测脚本到每个新文档，需在页面跳转前执行
func AntiDetectionHeadless() chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		res, err := cdp.Call(ctx, t, page.AddScriptToEvaluateOnNewDocument,
			page.AddScriptToEvaluateOnNewDocumentParams{Source: script})
		if err != nil {
			return err
		}
		fmt.Println("identifier: ", res.Identifier)
		return nil
	})
}
