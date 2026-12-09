package desktop

import "github.com/egoist/mygo/ui"

// ShowHostToasts delivers pending notifications during the lifetime of a window.
func ShowHostToasts(host interface{ TakeToast() string }) {
	c := ui.Current()
	show := func() {
		if message := host.TakeToast(); message != "" {
			c.Toast(message)
		}
	}
	show()
	if reactive, ok := host.(interface{ ToastView() string }); ok {
		ui.Watch(reactive.ToastView, func(message, _ string) {
			if message != "" {
				show()
			}
		})
	}
}
