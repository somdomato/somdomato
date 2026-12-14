package templates

// toastConfig fornece a configuração dos avisos (toasts), em JSON, que o
// layout embute em toda página para static/js/toast.js — mesmo esquema de
// SetTotalClicksSource: o servidor registra a fonte uma vez em vez de passar
// o valor por cada handler (ver httpserver.NewRouter).
var toastConfig func() string

// SetToastConfigSource registra a fonte da configuração dos avisos.
func SetToastConfigSource(fn func() string) {
	toastConfig = fn
}

func toastConfigJSON() string {
	if toastConfig == nil {
		return "{}"
	}
	return toastConfig()
}
