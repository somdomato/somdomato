package settings

import "testing"

func TestDefaultToastIsValid(t *testing.T) {
	if err := DefaultToast().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestToastValidate(t *testing.T) {
	cases := map[string]func(*Toast){
		"posição":         func(c *Toast) { c.Position = "middle" },
		"posição celular": func(c *Toast) { c.MobilePosition = "left" },
		"estilo":          func(c *Toast) { c.Style = "neon" },
		"duração curta":   func(c *Toast) { c.DurationSeconds = MinToastSeconds - 1 },
		"erro longo":      func(c *Toast) { c.ErrorDurationSeconds = MaxToastSeconds + 1 },
		"simultâneos":     func(c *Toast) { c.MaxVisible = 0 },
	}
	for name, mutate := range cases {
		c := DefaultToast()
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s: esperava erro de validação", name)
		}
	}
}
