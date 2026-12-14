package sitewechat

import (
	"bytes"
	"html/template"
	"net/http"

	"github.com/gin-gonic/gin"
)

var miniHandoffPage = template.Must(template.New("mini-handoff").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>账号登录</title>
<style>body{font:16px/1.65 system-ui,sans-serif;max-width:36rem;margin:3rem auto;padding:0 1.25rem;color:#213239}button{font:inherit;padding:.5rem 1rem}</style>
<main><h1>账号验证成功</h1>
<p id="status" role="status">正在返回小程序…</p>
<button type="button" id="back">返回小程序</button></main>
<script id="wechat-sdk" defer src="https://res.wx.qq.com/open/js/jweixin-1.6.0.js"></script>
<script nonce="{{.Nonce}}">
(function () {
	var message = document.getElementById('status');
	var button = document.getElementById('back');
	var sdk = document.getElementById('wechat-sdk');
	var match = /^#receipt=([A-Za-z0-9_-]{43})$/.exec(window.location.hash);
	if (!match) {
		message.textContent = '登录结果已失效，请返回小程序重新登录。';
		button.hidden = true;
		return;
	}
	var receipt = match[1];
	var attempt = 0;
	var sending = false;
	var checkedSDK;
	var bridgeTimeout;
	var started = false;
	var fallbackText = '正在等待小程序接收登录结果。若页面停留，请点“返回小程序”重试。';

	function handoff(invoke) {
		if (sending) return;
		sending = true;
		button.disabled = true;
		message.textContent = '正在返回小程序…';
		clearTimeout(bridgeTimeout);
		var current = ++attempt;
		var returning = false;
		var returnTimer;
		var timeout = setTimeout(failed, 3500);

		function failed() {
			if (current !== attempt || !sending) return;
			clearTimeout(timeout);
			clearTimeout(returnTimer);
			sending = false;
			button.disabled = false;
			message.textContent = fallbackText;
		}
		function returnToApp() {
			if (current !== attempt || !sending || returning) return;
			returning = true;
			clearTimeout(returnTimer);
			invoke('navigateBack', {delta: 1}, function () {}, failed);
		}

		// Some WebViews queue the message without invoking its callback.
		returnTimer = setTimeout(returnToApp, 400);
		invoke('postMessage', {receipt: receipt}, returnToApp, failed);
	}

	function connect() {
		if (!started || sending) return;
		var mini = window.wx && window.wx.miniProgram;
		var bridge = window.WeixinJSBridge;
		var hasSDK = mini && typeof mini.postMessage === 'function' && typeof mini.navigateBack === 'function';
		if (hasSDK && window.__wxjs_environment === 'miniprogram') {
			connectSDK(mini);
			return;
		}
		if (bridge && typeof bridge.invoke === 'function') {
			handoff(function (name, data, success, fail) {
				try {
					bridge.invoke('invokeMiniProgramAPI', {name: name, arg: data}, function (result) {
						var status = result && (result.err_msg || result.errMsg);
						if (status && !/(^|:)ok$/.test(status)) fail();
						else success();
					});
				} catch (error) { fail(); }
			});
			return;
		}
		if (!hasSDK || checkedSDK === mini) return;
		checkedSDK = mini;
		connectSDK(mini);
	}

	function connectSDK(mini) {
		handoff(function (name, data, success, fail) {
			var options = name === 'postMessage' ? {data: data} : data;
			options.success = success;
			options.fail = fail;
			try { mini[name](options); } catch (error) { fail(); }
		});
	}

	function start() {
		if (sending) return;
		started = true;
		clearTimeout(bridgeTimeout);
		bridgeTimeout = setTimeout(function () { message.textContent = fallbackText; }, 2500);
		connect();
	}
	var autoStart = setTimeout(start, 800);
	button.onclick = function () { clearTimeout(autoStart); checkedSDK = null; start(); };
	sdk.addEventListener('load', connect);
	document.addEventListener('WeixinJSBridgeReady', connect);
}());
</script></html>`))

func showMiniHandoff(c *gin.Context) {
	nonce, err := secret()
	if err != nil {
		c.String(http.StatusServiceUnavailable, "登录结果暂不可用，请重新发起")
		return
	}
	var page bytes.Buffer
	if err := miniHandoffPage.Execute(&page, struct{ Nonce string }{nonce}); err != nil {
		c.String(http.StatusServiceUnavailable, "登录结果暂不可用，请重新发起")
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; script-src https://res.wx.qq.com 'nonce-"+nonce+"'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
}
