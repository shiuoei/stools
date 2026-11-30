//go:build e2e

package main

// The automation endpoint is available only in an explicit test build.
import (
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/egoist/mygo/ui"
	"os"
)

// This window accepts text only. It never navigates, accesses the network or
// interacts with a user's browser, and is excluded from production builds.
func init() {
	if os.Getenv("STOOLS_TEST_BROWSER") != "1" {
		return
	}
	mygo.App.WhenReady(func() {
		var window *mygo.Window
		var address, status string
		var handle ui.Handle
		window = mygo.NewWindow(mygo.WindowOptions{Title: "STools Browser Test", Width: 620, Height: 240, Content: ui.View(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
				ui.Text(c, "仅用于受控键盘输入验证").Bold()
				ui.TextInput(c, &address).Label("测试地址栏").Bind(&handle).OnSubmit(func() { status = "已接收测试 URL" })
				ui.Text(c, status)
				ui.Button(c, "激活测试地址栏").OnClick(func() { window.Show(); window.Focus(); handle.Focus() })
			})
			c.OnShortcut(ui.Cmd, ui.KeyL, func() { handle.Focus(); handle.SelectAll() })
		})})
	})
}
