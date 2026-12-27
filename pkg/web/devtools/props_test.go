package devtools

import "testing"

const propsPage = `<!DOCTYPE html><body class=a><form id=f><input id=i type=text name=log class="input x" size=20 required style="color:red; margin: 1px"></form><button id=b popovertarget=p popovertargetaction=SHOW>x</button><div id=p popover data-k=1></div>`

func TestProps(t *testing.T) {
	like(t, "props", map[string]string{"/": propsPage},
		`Runtime.evaluate {"expression": "i.attributes", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "i.attributes[0]", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "document.createAttribute('data-x')"}`,
		`Runtime.evaluate {"expression": "i.validity", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "i.style", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "b.style", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "p.dataset", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "i.classList", "generatePreview": true}`,
		`Runtime.evaluate {"expression": "[b.popoverTargetAction, p.popoverTargetAction, b.popoverTargetAction = 'x', b.outerHTML].join()"}`,
		`PROPS i.attributes`,
		`PROPS i.validity`,
		`PROPS i.style`,
		`PROPS b.style`,
		`PROPS i.classList`,
		`PROPS i.attributes[0]`,
		`PROPS p`,
	)
}
