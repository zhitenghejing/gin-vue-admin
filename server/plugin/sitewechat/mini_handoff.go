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
<button type="button" id="back" hidden>返回小程序</button></main>
<script src="https://res.wx.qq.com/open/js/jweixin-1.6.0.js"></script>
<script nonce="{{.Nonce}}">
const status = document.getElementById('status');
const button = document.getElementById('back');
const miniProgram = window.wx && window.wx.miniProgram;
if (miniProgram) {
	miniProgram.getEnv(function (env) {
		if (!env.miniprogram) {
			status.textContent = '请返回微信小程序，从账号密码登录入口重新发起。';
			return;
		}
		button.onclick = function () {
			miniProgram.postMessage({data: {receipt: {{.Receipt}}}});
			miniProgram.navigateBack({delta: 1});
		};
		button.hidden = false;
		button.click();
	});
} else {
	status.textContent = '请返回微信小程序，从账号密码登录入口重新发起。';
}
</script></html>`))

func showMiniHandoff(c *gin.Context, receipt string) {
	nonce, err := secret()
	if err != nil {
		c.String(http.StatusServiceUnavailable, "登录结果暂不可用，请重新发起")
		return
	}
	var page bytes.Buffer
	if err := miniHandoffPage.Execute(&page, struct{ Nonce, Receipt string }{nonce, receipt}); err != nil {
		c.String(http.StatusServiceUnavailable, "登录结果暂不可用，请重新发起")
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; script-src https://res.wx.qq.com 'nonce-"+nonce+"'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
}
