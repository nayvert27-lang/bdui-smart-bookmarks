// Пакет bdui превращает сохранённые документы экранов и данные пользователя в готовые ответы BDUI.
package bdui

import (
	"html"
	"regexp"
	"strings"

	"bdui-core/internal/model"
)

var tmplRe = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.]+)\s*\}\}`)

// expand заменяет плейсхолдеры {{var}}. Неизвестные переменные становятся "".
// При escape=true подставляемые значения экранируются для HTML (сам текст пишет
// администратор и он может содержать <b>/<i>; значения от пользователей, например заголовки, — нет).
func expand(s string, vars map[string]string, escape bool) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return tmplRe.ReplaceAllStringFunc(s, func(m string) string {
		key := tmplRe.FindStringSubmatch(m)[1]
		v := vars[key]
		if escape {
			return html.EscapeString(v)
		}
		return v
	})
}

func expandAction(a *model.Action, vars map[string]string) *model.Action {
	if a == nil {
		return nil
	}
	out := *a
	out.Screen = expand(a.Screen, vars, false)
	out.URL = expand(a.URL, vars, false)
	out.Name = expand(a.Name, vars, false)
	out.Mode = expand(a.Mode, vars, false)
	out.Text = expand(a.Text, vars, false)
	if a.Params != nil {
		out.Params = make(map[string]string, len(a.Params))
		for k, v := range a.Params {
			out.Params[k] = expand(v, vars, false)
		}
	}
	out.Then = expandAction(a.Then, vars)
	return &out
}

func mergeVars(base map[string]string, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// check вычисляет условие show_if; ведущий "!" инвертирует его. Пусто = всегда истина.
// Неизвестные имена дают false, чтобы опечатка скрывала блок, а не показывала его всем.
func check(cond string, conds map[string]bool) bool {
	if cond == "" {
		return true
	}
	if strings.HasPrefix(cond, "!") {
		return !conds[strings.TrimPrefix(cond, "!")]
	}
	return conds[cond]
}
