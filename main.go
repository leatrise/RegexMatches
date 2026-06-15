package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
)

type Rule struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Flags   string `json:"flags"`
}

type MatchRequest struct {
	Input string `json:"input"`
	Rules []Rule `json:"rules"`
}

type MatchResponse struct {
	Results []RuleResult `json:"results"`
}

type WorkspaceState struct {
	Input string `json:"input"`
	Rules []Rule `json:"rules"`
}

type RuleResult struct {
	Name        string          `json:"name"`
	Pattern     string          `json:"pattern"`
	Flags       string          `json:"flags"`
	Matched     bool            `json:"matched"`
	Error       string          `json:"error,omitempty"`
	MatchCount  int             `json:"matchCount"`
	Matches     []SingleMatch   `json:"matches"`
	NamedFields map[string]bool `json:"namedFields,omitempty"`
}

type SingleMatch struct {
	Text   string         `json:"text"`
	Start  int            `json:"start"`
	End    int            `json:"end"`
	Groups []CaptureGroup `json:"groups"`
}

type CaptureGroup struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Matched bool   `json:"matched"`
}

var workspaceFile = "regexmatches-workspace.json"

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", indexHandler)
	mux.HandleFunc("/api/match", matchHandler)
	mux.HandleFunc("/api/workspace", workspaceHandler)

	addr := ":18473"
	log.Printf("regex matcher listening on http://localhost%s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pageTemplate.Execute(w, nil); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func matchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req MatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}

	results := EvaluateRules(req.Input, req.Rules)
	writeJSON(w, http.StatusOK, MatchResponse{Results: results})
}

func workspaceHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		state, err := LoadWorkspace()
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "saved workspace not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, state)
	case http.MethodPost:
		var state WorkspaceState
		if err := json.NewDecoder(r.Body).Decode(&state); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if err := SaveWorkspace(state); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved", "file": workspaceFile})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func SaveWorkspace(state WorkspaceState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp := workspaceFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, workspaceFile)
}

func LoadWorkspace() (WorkspaceState, error) {
	data, err := os.ReadFile(workspaceFile)
	if err != nil {
		return WorkspaceState{}, err
	}
	var state WorkspaceState
	if err := json.Unmarshal(data, &state); err != nil {
		return WorkspaceState{}, err
	}
	return state, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write json: %v", err)
	}
}

func EvaluateRules(input string, rules []Rule) []RuleResult {
	results := make([]RuleResult, 0, len(rules))
	for i, rule := range rules {
		result := RuleResult{
			Name:    strings.TrimSpace(rule.Name),
			Pattern: rule.Pattern,
			Flags:   strings.TrimSpace(rule.Flags),
			Matches: []SingleMatch{},
		}
		if result.Name == "" {
			result.Name = fmt.Sprintf("Rule %d", i+1)
		}

		re, err := compileRule(rule)
		if err != nil {
			result.Error = err.Error()
			results = append(results, result)
			continue
		}

		names := re.GetGroupNames()
		result.NamedFields = namedFieldSet(names)
		inputRunes := []rune(input)

		regexMatch, err := re.FindRunesMatch(inputRunes)
		if err != nil {
			result.Error = err.Error()
			results = append(results, result)
			continue
		}

		for regexMatch != nil {
			result.MatchCount++
			result.Matched = true
			start := regexMatch.Index
			end := regexMatch.Index + regexMatch.Length
			match := SingleMatch{
				Text:   string(inputRunes[start:end]),
				Start:  start,
				End:    end,
				Groups: []CaptureGroup{},
			}
			for groupIndex, group := range regexMatch.Groups()[1:] {
				name := group.Name
				if name == "" || isNumber(name) {
					name = "$" + itoa(groupIndex+1)
				}
				capture := CaptureGroup{Name: name, Start: -1, End: -1}
				if len(group.Captures) > 0 {
					capture.Matched = true
					capture.Start = group.Index
					capture.End = group.Index + group.Length
					capture.Value = group.String()
				}
				match.Groups = append(match.Groups, capture)
			}
			result.Matches = append(result.Matches, match)

			regexMatch, err = re.FindNextMatch(regexMatch)
			if err != nil {
				result.Error = err.Error()
				break
			}
		}
		results = append(results, result)
	}
	return results
}

func compileRule(rule Rule) (*regexp2.Regexp, error) {
	pattern := strings.TrimSpace(rule.Pattern)
	if pattern == "" {
		return nil, errors.New("pattern is empty")
	}

	options, err := regexOptions(rule.Flags)
	if err != nil {
		return nil, err
	}
	// regexp2 uses .NET-style named groups. Accept Python/RE2-style names because
	// regex101 examples often use them and the previous Go engine documented them.
	pattern = strings.ReplaceAll(pattern, "(?P<", "(?<")
	re, err := regexp2.Compile(pattern, options)
	if err != nil {
		return nil, err
	}
	re.MatchTimeout = 2 * time.Second
	return re, nil
}

func regexOptions(flags string) (regexp2.RegexOptions, error) {
	flags = strings.TrimSpace(flags)

	options := regexp2.None
	for _, flag := range flags {
		switch flag {
		case 'i':
			options |= regexp2.IgnoreCase
		case 'm':
			options |= regexp2.Multiline
		case 's':
			options |= regexp2.Singleline
		case 'g':
			// All matches are always returned.
		default:
			return regexp2.None, errors.New("unsupported flag: " + string(flag))
		}
	}
	return options, nil
}

func namedFieldSet(names []string) map[string]bool {
	fields := map[string]bool{}
	for _, name := range names {
		if name != "" && !isNumber(name) {
			fields[name] = true
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

func isNumber(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Regex Matches</title>
  <style>
    :root {
      --bg: #111827;
      --panel: #182235;
      --panel-2: #101827;
      --line: #2d3b53;
      --text: #e5e7eb;
      --muted: #9ca3af;
      --accent: #22c55e;
      --warn: #f59e0b;
      --bad: #ef4444;
      --field: #38bdf8;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      background: var(--bg);
      color: var(--text);
      font: 14px/1.5 ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    }
    header {
      height: 56px;
      display: flex;
      align-items: center;
      justify-content: space-between;
      padding: 0 20px;
      border-bottom: 1px solid var(--line);
      background: #0f172a;
    }
    h1 { margin: 0; font-size: 18px; font-weight: 700; letter-spacing: 0; }
    .header-actions {
      display: flex;
      align-items: center;
      gap: 8px;
    }
    .status {
      min-width: 120px;
      text-align: right;
      color: var(--muted);
      font-size: 12px;
    }
    main {
      display: grid;
      grid-template-columns: minmax(360px, 0.95fr) minmax(420px, 1.05fr);
      min-height: calc(100vh - 56px);
    }
    section {
      min-width: 0;
      border-right: 1px solid var(--line);
    }
    section:last-child { border-right: 0; }
    .toolbar {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      height: 48px;
      padding: 0 14px;
      border-bottom: 1px solid var(--line);
      background: var(--panel-2);
    }
    .toolbar strong { font-size: 13px; color: #cbd5e1; }
    button {
      border: 1px solid #3b4a63;
      color: var(--text);
      background: #233049;
      border-radius: 6px;
      height: 32px;
      padding: 0 10px;
      cursor: pointer;
    }
    button:hover { border-color: #64748b; }
    .primary { background: #166534; border-color: #22c55e; }
    .editor, .results { padding: 14px; }
    textarea, input {
      width: 100%;
      border: 1px solid #36445d;
      background: #0b1220;
      color: var(--text);
      border-radius: 6px;
      outline: none;
      font: 13px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    }
    textarea { min-height: 190px; resize: vertical; padding: 12px; }
    input { height: 36px; padding: 0 10px; }
    label { display: block; margin: 0 0 8px; color: var(--muted); font-size: 12px; }
    .rule {
      display: grid;
      grid-template-columns: minmax(110px, .55fr) minmax(190px, 1.45fr) 74px 36px;
      gap: 8px;
      align-items: end;
      padding: 10px;
      margin-bottom: 10px;
      border: 1px solid var(--line);
      border-radius: 8px;
      background: var(--panel);
    }
    .remove { padding: 0; color: #fecaca; }
    .summary {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 10px;
      margin-bottom: 14px;
    }
    .stat {
      padding: 12px;
      border: 1px solid var(--line);
      border-radius: 8px;
      background: var(--panel);
    }
    .stat span { display: block; color: var(--muted); font-size: 12px; }
    .stat b { font-size: 22px; }
    .result {
      border: 1px solid var(--line);
      border-radius: 8px;
      background: var(--panel);
      margin-bottom: 12px;
      overflow: hidden;
    }
    .result-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      padding: 10px 12px;
      border-bottom: 1px solid var(--line);
      background: #121b2c;
    }
    .badge {
      display: inline-flex;
      align-items: center;
      min-height: 24px;
      padding: 2px 8px;
      border-radius: 999px;
      font-size: 12px;
      border: 1px solid;
      white-space: nowrap;
    }
    .ok { color: #bbf7d0; border-color: #16a34a; background: #052e16; }
    .miss { color: #fed7aa; border-color: #f59e0b; background: #431407; }
    .err { color: #fecaca; border-color: #ef4444; background: #450a0a; }
    .result-body { padding: 12px; }
    code, pre {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 13px;
    }
    pre {
      margin: 8px 0 0;
      white-space: pre-wrap;
      word-break: break-word;
      color: #cbd5e1;
    }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td {
      padding: 7px 8px;
      border-bottom: 1px solid #2a3850;
      text-align: left;
      vertical-align: top;
    }
    th { color: var(--muted); font-size: 12px; font-weight: 600; }
    .field-name { color: var(--field); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
    .hint { color: var(--muted); font-size: 12px; }
    .pattern { color: #c4b5fd; }
    @media (max-width: 860px) {
      main { grid-template-columns: 1fr; }
      section { border-right: 0; border-bottom: 1px solid var(--line); }
      .rule { grid-template-columns: 1fr; }
      .summary { grid-template-columns: 1fr; }
    }
  </style>
</head>
<body>
  <header>
    <h1>Regex Matches</h1>
    <div class="header-actions">
      <span class="status" id="saveStatus"></span>
      <button id="loadBtn">读取</button>
      <button id="saveBtn">保存</button>
      <button class="primary" id="runBtn">运行匹配</button>
    </div>
  </header>
  <main>
    <section>
      <div class="toolbar">
        <strong>测试文本</strong>
        <button id="exampleBtn">示例</button>
      </div>
      <div class="editor">
        <label for="inputText">Input</label>
        <textarea id="inputText" spellcheck="false">time=2026-05-30 level=info user=alice id=42
time=2026-05-30 level=error user=bob id=77 message="timeout"</textarea>
      </div>
      <div class="toolbar">
        <strong>规则列表</strong>
        <button id="addRuleBtn">添加规则</button>
      </div>
      <div class="editor" id="rules"></div>
    </section>
    <section>
      <div class="toolbar">
        <strong>匹配结果</strong>
        <span class="hint">支持前瞻和命名捕获：(?P&lt;name&gt;...) / (?&lt;name&gt;...)</span>
      </div>
      <div class="results" id="results"></div>
    </section>
  </main>
  <script>
    const rulesEl = document.querySelector('#rules');
    const resultsEl = document.querySelector('#results');
    const inputEl = document.querySelector('#inputText');
    const saveStatusEl = document.querySelector('#saveStatus');
    let isHydrating = false;
    const initialRules = [
      { name: 'Log fields', pattern: 'time=(?P<time>\\S+) level=(?P<level>\\w+) user=(?P<user>\\w+) id=(?P<id>\\d+)', flags: 'm' },
      { name: 'Error line', pattern: 'level=error.*message="(?P<message>[^"]+)"', flags: '' },
      { name: 'Email', pattern: '(?P<email>[\\w.+-]+@[\\w.-]+)', flags: 'i' }
    ];

    function renderRules(rules) {
      rulesEl.innerHTML = '';
      rules.forEach(addRule);
    }

    function addRule(rule = { name: '', pattern: '', flags: '' }) {
      const row = document.createElement('div');
      row.className = 'rule';
      row.innerHTML = ` + "`" + `
        <div>
          <label>名称</label>
          <input class="rule-name" value="${escapeAttr(rule.name)}" placeholder="Rule name">
        </div>
        <div>
          <label>正则</label>
          <input class="rule-pattern" value="${escapeAttr(rule.pattern)}" placeholder="(?P<field>...)">
        </div>
        <div>
          <label>Flags</label>
          <input class="rule-flags" value="${escapeAttr(rule.flags)}" placeholder="ims">
        </div>
        <button class="remove" title="删除规则">x</button>
      ` + "`" + `;
      row.querySelector('.remove').addEventListener('click', () => {
        row.remove();
        handleWorkspaceChanged();
      });
      row.querySelectorAll('input').forEach(input => input.addEventListener('input', handleWorkspaceChanged));
      rulesEl.appendChild(row);
    }

    function collectRules() {
      return [...document.querySelectorAll('.rule')].map(row => ({
        name: row.querySelector('.rule-name').value,
        pattern: row.querySelector('.rule-pattern').value,
        flags: row.querySelector('.rule-flags').value
      })).filter(rule => rule.name.trim() || rule.pattern.trim());
    }

    function currentWorkspace() {
      return { input: inputEl.value, rules: collectRules() };
    }

    async function run() {
      const response = await fetch('/api/match', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ input: inputEl.value, rules: collectRules() })
      });
      const data = await response.json();
      renderResults(data.results || []);
    }

    async function saveWorkspace() {
      if (isHydrating) return;
      const response = await fetch('/api/workspace', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(currentWorkspace())
      });
      const data = await response.json().catch(() => ({}));
      if (!response.ok) {
        setStatus(data.error || '保存失败', true);
        return;
      }
      setStatus('已保存到 ' + (data.file || '文件'));
    }

    async function loadWorkspace() {
      const response = await fetch('/api/workspace');
      const data = await response.json().catch(() => ({}));
      if (!response.ok) {
        setStatus(data.error || '读取失败', true);
        return;
      }
      applyWorkspace(data);
      setStatus('已读取');
      run();
    }

    async function loadWorkspaceOnStart() {
      const response = await fetch('/api/workspace');
      const data = await response.json().catch(() => ({}));
      if (response.ok) {
        applyWorkspace(data);
        setStatus('已自动读取');
        run();
        return;
      }
      if (response.status === 404) {
        renderRules(initialRules);
        run();
        queueAutoSave();
        return;
      }
      renderRules(initialRules);
      setStatus(data.error || '自动读取失败', true);
      run();
    }

    function applyWorkspace(data) {
      isHydrating = true;
      inputEl.value = data.input || '';
      renderRules(Array.isArray(data.rules) ? data.rules : []);
      isHydrating = false;
    }

    function handleWorkspaceChanged() {
      if (isHydrating) return;
      debouncedRun();
      queueAutoSave();
    }

    const debouncedRun = debounce(run, 180);
    const queueAutoSave = debounce(async () => {
      await saveWorkspace();
    }, 650);

    function setStatus(message, isError = false) {
      saveStatusEl.textContent = message;
      saveStatusEl.style.color = isError ? '#fecaca' : '#bbf7d0';
      clearTimeout(setStatus.timer);
      setStatus.timer = setTimeout(() => {
        saveStatusEl.textContent = '';
      }, 2600);
    }

    function renderResults(results) {
      const matched = results.filter(item => item.matched).length;
      const errors = results.filter(item => item.error).length;
      const totalMatches = results.reduce((sum, item) => sum + item.matchCount, 0);
      resultsEl.innerHTML = ` + "`" + `
        <div class="summary">
          <div class="stat"><span>成功规则</span><b>${matched}</b></div>
          <div class="stat"><span>总匹配数</span><b>${totalMatches}</b></div>
          <div class="stat"><span>错误规则</span><b>${errors}</b></div>
        </div>
      ` + "`" + ` + results.map(renderResult).join('');
    }

    function renderResult(item) {
      const badge = item.error
        ? '<span class="badge err">编译错误</span>'
        : item.matched ? '<span class="badge ok">匹配成功</span>' : '<span class="badge miss">未匹配</span>';
      const body = item.error ? ` + "`" + `<pre>${escapeHTML(item.error)}</pre>` + "`" + ` : renderMatches(item);
      return ` + "`" + `
        <article class="result">
          <div class="result-head">
            <div>
              <strong>${escapeHTML(item.name)}</strong>
              <pre class="pattern">${escapeHTML(item.pattern)}</pre>
            </div>
            ${badge}
          </div>
          <div class="result-body">${body}</div>
        </article>
      ` + "`" + `;
    }

    function renderMatches(item) {
      if (!item.matched) return '<span class="hint">该规则没有命中当前文本。</span>';
      return item.matches.map((match, index) => ` + "`" + `
        <div>
          <strong>Match ${index + 1}</strong>
          <span class="hint"> [${match.start}, ${match.end})</span>
          <pre>${escapeHTML(match.text)}</pre>
          ${renderGroups(match.groups)}
        </div>
      ` + "`" + `).join('');
    }

    function renderGroups(groups) {
      if (!groups.length) return '<p class="hint">没有捕获分组。</p>';
      return ` + "`" + `
        <table>
          <thead><tr><th>字段</th><th>值</th><th>范围</th></tr></thead>
          <tbody>
            ${groups.map(group => ` + "`" + `
              <tr>
                <td class="field-name">${escapeHTML(group.name)}</td>
                <td>${group.matched ? escapeHTML(group.value) : '<span class="hint">未捕获</span>'}</td>
                <td>${group.matched ? '[' + group.start + ', ' + group.end + ')' : '-'}</td>
              </tr>
            ` + "`" + `).join('')}
          </tbody>
        </table>
      ` + "`" + `;
    }

    function escapeHTML(value) {
      return String(value).replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
    }

    function escapeAttr(value) {
      return escapeHTML(value).replace(/` + "`" + `/g, '&#96;');
    }

    function debounce(fn, wait) {
      let id;
      return (...args) => {
        clearTimeout(id);
        id = setTimeout(() => fn(...args), wait);
      };
    }

    document.querySelector('#runBtn').addEventListener('click', run);
    document.querySelector('#saveBtn').addEventListener('click', saveWorkspace);
    document.querySelector('#loadBtn').addEventListener('click', loadWorkspace);
    document.querySelector('#addRuleBtn').addEventListener('click', () => {
      addRule();
      handleWorkspaceChanged();
    });
    document.querySelector('#exampleBtn').addEventListener('click', () => {
      inputEl.value = 'order=SO-1001 amount=129.50 user=amy email=amy@example.com\norder=SO-1002 amount=20 user=li';
      renderRules([
        { name: 'Order', pattern: 'order=(?P<order>SO-\\d+) amount=(?P<amount>\\d+(?:\\.\\d+)?) user=(?P<user>\\w+)', flags: 'm' },
        { name: 'Email', pattern: '(?P<email>[\\w.+-]+@[\\w.-]+)', flags: 'i' }
      ]);
      handleWorkspaceChanged();
    });
    inputEl.addEventListener('input', handleWorkspaceChanged);
    loadWorkspaceOnStart();
  </script>
</body>
</html>`))
