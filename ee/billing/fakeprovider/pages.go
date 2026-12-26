//go:build devkeys

package fakeprovider

import (
	"html/template"
	"net/http"
)

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Fake payments</title></head>
<body style="font: 16px sans-serif; max-width: 30rem; margin: 3rem auto; padding: 0 1rem">
<h1>{{.Title}}</h1>
<p>{{.Text}}</p>
<form method="post">
{{range .Buttons}}<button name="do" value="{{.Do}}" style="display: block; margin: 1rem 0; padding: .5rem 1rem">{{.Label}}</button>
{{end}}</form>
</body></html>
`))

type button struct{ Do, Label string }

func (p *Provider) find(w http.ResponseWriter, r *http.Request) (page, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	found, ok := p.pages[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
	}
	return found, ok
}

func (p *Provider) show(w http.ResponseWriter, r *http.Request) {
	found, ok := p.find(w, r)
	if !ok {
		return
	}
	var data struct {
		Title, Text string
		Buttons     []button
	}
	switch m := found.manage; {
	case found.order != nil:
		data.Title, data.Text = "Pay for "+found.order.Product, "This is a test. Nobody pays anything."
		data.Buttons = []button{{"pay", "Pay"}, {"cancel", "Back without paying"}}
	case m.Change != "":
		data.Title, data.Text = "Change to "+m.Change, "The subscription goes on with the new price."
		data.Buttons = []button{{"change", "Confirm"}, {"back", "Back"}}
	case m.Cancel:
		data.Title, data.Text = "Cancel the subscription", "It ends when the month is over that is paid for."
		data.Buttons = []button{{"later", "Cancel subscription"}, {"back", "Back"}}
	default:
		data.Title, data.Text = "Payment method and address", "This is a test. There is nothing to type in."
		data.Buttons = []button{{"recover", "Pay the open invoice"}, {"back", "Back"}}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = pageTemplate.Execute(w, data) // the client is gone
}

func (p *Provider) press(w http.ResponseWriter, r *http.Request) {
	found, ok := p.find(w, r)
	if !ok {
		return
	}
	var err error
	var back string
	do := r.PostFormValue("do")
	if found.order != nil {
		if back = found.order.Cancelled; do == "pay" {
			back = found.order.Paid
			err = p.Subscribe(found.order.Customer, found.order.Product, found.order.Seats, found.order.TrialDays)
		}
	} else {
		back = found.manage.Return
		switch do {
		case "change":
			err = p.Change(found.manage.Customer, found.manage.Change)
		case "later":
			err = p.CancelLater(found.manage.Customer)
		case "recover":
			if live, ok := p.Live(found.manage.Customer); ok && live.FailedAt != nil {
				err = p.Recover(found.manage.Customer)
			}
		}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
