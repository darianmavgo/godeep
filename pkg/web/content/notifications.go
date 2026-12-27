package content

import "context"

// Notifications is what a site must be allowed for Notification.requestPermission
// and new Notification(...).
const Notifications = "notifications"

// requestNotificationPermission asks the person, unless they have answered,
// and resolves the script's Notification.requestPermission promise id.
func (p *Page) requestNotificationPermission(id int) {
	p.spawn(func(context.Context) {
		ctx := p.ctxOrBG()
		answer := "default"
		if st := p.sitePermissionState(Notifications, "site_permission.notifications"); st == "granted" || st == "denied" {
			answer = st
		} else if p.asks.ask(ctx, Notifications) {
			answer = "granted"
		} else if st := p.sitePermissionState(Notifications, "site_permission.notifications"); st == "granted" || st == "denied" {
			answer = st
		}
		p.post(func() { _, _ = p.Runtime.Call("__notificationPermissionResult", id, answer) })
	})
}

// showNotification delivers a desktop notification when the site is allowed.
func (p *Page) showNotification(title, body string) bool {
	if p.sitePermissionState(Notifications, "site_permission.notifications") != "granted" {
		return false
	}
	if p.asks != nil && p.asks.Notify != nil {
		p.asks.Notify(title, body)
	}
	return true
}
