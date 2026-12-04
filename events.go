package main

func (a *App) emit(name string, data ...any) {
	if a.native != nil {
		a.native.event(name, data...)
	}
}

type messageOptions struct{ Title, Message string }

func (a *App) startupNotice(options messageOptions) {
	if a.native != nil {
		go messageBox(options.Title, options.Message, mbOK|mbIconWarning)
	}
}
