// QuestLog progressive enhancement layer. Everything here only talks to the
// same-origin JSON endpoints under /api/.
(function () {
  "use strict";

  function toast(message, isError) {
    var el = document.getElementById("toast");
    if (!el) return;
    el.textContent = message;
    el.classList.toggle("toast-error", !!isError);
    el.hidden = false;
    el.classList.add("is-visible");
    window.clearTimeout(toast._t);
    toast._t = window.setTimeout(function () {
      el.classList.remove("is-visible");
      window.setTimeout(function () { el.hidden = true; }, 220);
    }, 3200);
  }

  function api(method, url, body) {
    return fetch(url, {
      method: method,
      headers: { "Content-Type": "application/json", "Accept": "application/json" },
      credentials: "same-origin",
      body: body === undefined ? undefined : JSON.stringify(body)
    }).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (data) {
        if (!res.ok) {
          throw new Error(data.error || "Request failed (" + res.status + ")");
        }
        return data;
      });
    });
  }

  // ---------------------------------------------------------------- board helpers

  function updateEmptyState(listId, emptyId) {
    var list = document.getElementById(listId);
    var empty = document.getElementById(emptyId);
    if (!list || !empty) return;
    empty.hidden = list.querySelector("[data-task-card]") !== null;
  }

  function updateBoardCounts() {
    var active = document.getElementById("active-list");
    var cleared = document.getElementById("cleared-list");
    var activeCount = document.querySelector('[data-count="active"]');
    var clearedCount = document.querySelector('[data-count="cleared"]');
    if (activeCount && active) {
      activeCount.textContent = String(active.querySelectorAll("[data-task-card]").length);
    }
    if (clearedCount && cleared) {
      clearedCount.textContent = String(cleared.querySelectorAll("[data-task-card]").length);
    }
    updateEmptyState("active-list", "active-empty");
    updateEmptyState("cleared-list", "cleared-empty");
  }

  function setCardPill(card, completed, timeLabel) {
    if (!card) return;
    var pill = card.querySelector(".pill-due, .pill-done");
    if (!pill) return;
    if (completed) {
      pill.classList.remove("pill-due", "pill-overdue");
      pill.classList.add("pill-done");
      pill.textContent = timeLabel || "Cleared";
    } else {
      pill.classList.remove("pill-done");
      pill.classList.add("pill-due");
      pill.textContent = card.getAttribute("data-due-label") || "Active";
    }
  }

  // applyCompletionResult updates progress UI and moves a card on the board.
  function applyCompletionResult(result, source) {
    var card = source.closest("[data-task-card]");
    var scope = source.closest("#objectives");

    if (result.total_count > 0) {
      var pct = Math.round((result.done_count / result.total_count) * 100);
      var fill = card ? card.querySelector("[data-progress-fill]") : (scope ? scope.querySelector("[data-progress-fill]") : null);
      var text = card ? card.querySelector("[data-progress-text]") : (scope ? scope.querySelector("[data-objective-status]") : null);
      if (fill) {
        fill.style.width = pct + "%";
        var bar = fill.closest(".progress");
        if (bar) bar.setAttribute("aria-valuenow", String(result.done_count));
      }
      if (text) text.textContent = result.done_count + "/" + result.total_count + " Objectives";
      if (scope) {
        var status = scope.querySelector("[data-objective-status]");
        if (status) status.textContent = result.done_count + "/" + result.total_count + " Objectives";
      }
    }

    if (!card) return;
    var activeList = document.getElementById("active-list");
    var clearedList = document.getElementById("cleared-list");
    var inBoard = (activeList && activeList.contains(card)) || (clearedList && clearedList.contains(card));
    if (!inBoard) {
      // Cards outside the Quest Board change list membership on completion;
      // reload so the server can regroup/filter them accurately.
      window.location.reload();
      return;
    }

    if (result.completed && activeList && activeList.contains(card)) {
      card.classList.add("is-cleared");
      setCardPill(card, true, "Cleared");
      if (clearedList) {
        var empty = document.getElementById("cleared-empty");
        if (empty) empty.hidden = true;
        clearedList.insertBefore(card, clearedList.firstChild);
      }
      updateBoardCounts();
    } else if (!result.completed && clearedList && clearedList.contains(card)) {
      card.classList.remove("is-cleared");
      setCardPill(card, false);
      if (activeList) activeList.appendChild(card);
      updateBoardCounts();
    } else {
      setCardPill(card, !!result.completed);
      updateBoardCounts();
    }
  }

  document.addEventListener("change", function (ev) {
    var t = ev.target;
    if (!(t instanceof HTMLInputElement)) return;

    if (t.classList.contains("stage-toggle")) {
      var isDone = t.checked;
      t.disabled = true;
      api("PATCH", "/api/stages/" + encodeURIComponent(t.dataset.stageId), { is_done: isDone })
        .then(function (result) {
          applyCompletionResult(result, t);
        })
        .catch(function (err) {
          t.checked = !isDone;
          toast(err.message || "Could not update objective", true);
        })
        .finally(function () { t.disabled = false; });
      return;
    }

    if (t.classList.contains("task-complete")) {
      var completed = t.checked;
      t.disabled = true;
      api("PATCH", "/api/tasks/" + encodeURIComponent(t.dataset.taskId) + "/complete", { completed: completed })
        .then(function (result) {
          applyCompletionResult(result, t);
        })
        .catch(function (err) {
          t.checked = !completed;
          toast(err.message || "Could not update quest", true);
        })
        .finally(function () { t.disabled = false; });
    }
  });

  // ---------------------------------------------------------------- reclaim

  document.addEventListener("click", function (ev) {
    var btn = ev.target instanceof Element ? ev.target.closest("[data-reclaim]") : null;
    if (!btn) return;
    ev.preventDefault();
    var id = btn.getAttribute("data-reclaim");
    var today = btn.getAttribute("data-today");
    btn.disabled = true;
    api("PATCH", "/api/tasks/" + encodeURIComponent(id) + "/reschedule", { scheduled_date: today })
      .then(function () {
        window.location.reload();
      })
      .catch(function (err) {
        btn.disabled = false;
        toast(err.message || "Could not reclaim quest", true);
      });
  });

  // ---------------------------------------------------------------- quick add dialog

  var dialog = document.getElementById("quick-dialog");
  var quickForm = document.getElementById("quick-form");
  if (dialog && quickForm) {
    document.querySelectorAll("[data-open-quick]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var err = document.getElementById("quick-error");
        if (err) err.hidden = true;
        if (typeof dialog.showModal === "function") {
          dialog.showModal();
          var input = quickForm.querySelector('input[name="title"]');
          if (input) input.focus();
        } else {
          window.location.href = "/tasks/new";
        }
      });
    });
    document.querySelectorAll("[data-close-quick]").forEach(function (btn) {
      btn.addEventListener("click", function () { dialog.close(); });
    });
    dialog.addEventListener("click", function (ev) {
      if (ev.target === dialog) dialog.close();
    });
    quickForm.addEventListener("submit", function (ev) {
      ev.preventDefault();
      var err = document.getElementById("quick-error");
      var title = quickForm.querySelector('input[name="title"]').value;
      var due = quickForm.querySelector('input[name="due_date"]').value;
      var payload = { title: title };
      if (due) payload.due_date = due;
      if (err) err.hidden = true;
      api("POST", "/api/tasks/quick", payload)
        .then(function () {
          dialog.close();
          window.location.reload();
        })
        .catch(function (e) {
          if (err) {
            err.textContent = e.message || "Could not add quest";
            err.hidden = false;
          }
        });
    });
  }

  // ---------------------------------------------------------------- confirm forms

  document.addEventListener("submit", function (ev) {
    var form = ev.target;
    if (!(form instanceof HTMLFormElement)) return;
    var msg = form.getAttribute("data-confirm-form");
    if (msg && !window.confirm(msg)) {
      ev.preventDefault();
    }
  });

  // ---------------------------------------------------------------- timetable day tabs (mobile)

  document.querySelectorAll("[data-timetable]").forEach(function (root) {
    var tabs = root.querySelectorAll("[data-day-tab]");
    var panels = root.querySelectorAll("[data-day-panel]");
    function selectDay(token) {
      tabs.forEach(function (tab) {
        var on = tab.getAttribute("data-day-tab") === token;
        tab.classList.toggle("is-active", on);
        tab.setAttribute("aria-selected", on ? "true" : "false");
      });
      panels.forEach(function (panel) {
        panel.classList.toggle("is-active", panel.getAttribute("data-day-panel") === token);
      });
    }
    tabs.forEach(function (tab) {
      tab.addEventListener("click", function () {
        selectDay(tab.getAttribute("data-day-tab"));
      });
    });
    var initial = root.querySelector("[data-day-tab].is-active");
    if (initial) selectDay(initial.getAttribute("data-day-tab"));
  });

  // ---------------------------------------------------------------- mobile: collapse Cleared Today

  var cleared = document.getElementById("cleared-today");
  if (cleared && window.matchMedia && window.matchMedia("(max-width: 768px)").matches) {
    cleared.open = false;
  }

  // ---------------------------------------------------------------- repeat controls on quest editor

  var repeatSelect = document.querySelector("[data-repeat-select]");
  if (repeatSelect) {
    var repeatDaysWrap = document.querySelector("[data-repeat-days]");
    var repeatCheckboxes = repeatDaysWrap ? Array.prototype.slice.call(repeatDaysWrap.querySelectorAll('input[name="repeat_days"]')) : [];
    var scheduledInput = document.querySelector('input[name="scheduled_date"]');
    var scheduledHint = document.querySelector("[data-scheduled-hint]");
    var repeatHint = document.querySelector("[data-repeat-hint]");
    var dueInput = document.querySelector("[data-due-input]");
    var dueLabel = document.querySelector("[data-due-label]");
    var jsWeekdays = ["SU", "MO", "TU", "WE", "TH", "FR", "SA"];

    var weekdayFromDate = function (value) {
      if (!/^\d{4}-\d{2}-\d{2}$/.test(value || "")) return null;
      var parts = value.split("-").map(Number);
      var d = new Date(Date.UTC(parts[0], parts[1] - 1, parts[2]));
      if (isNaN(d.getTime())) return null;
      return jsWeekdays[d.getUTCDay()];
    };
    var defaultRepeatWeekday = function () {
      var fromSched = scheduledInput ? weekdayFromDate(scheduledInput.value) : null;
      return fromSched || (repeatDaysWrap && repeatDaysWrap.getAttribute("data-today-weekday")) || "MO";
    };
    var syncRepeatControls = function (resetDays) {
      var mode = repeatSelect.value;
      var repeating = mode !== "none";
      if (repeatDaysWrap) repeatDaysWrap.hidden = !repeating;
      if (dueInput) dueInput.disabled = repeating;
      if (dueLabel) dueLabel.textContent = repeating ? "Due date (not used when repeating)" : "Due date";
      if (scheduledHint) scheduledHint.textContent = repeating ? "first repeat day" : "when you'll tackle it";
      if (repeatHint) {
        repeatHint.textContent = mode === "daily" ? "— defaults to every day" : (mode === "weekly" ? "— defaults to the start day's weekday" : "");
      }
      if (resetDays) {
        if (mode === "daily") {
          repeatCheckboxes.forEach(function (cb) { cb.checked = true; });
        } else if (mode === "weekly") {
          var day = defaultRepeatWeekday();
          repeatCheckboxes.forEach(function (cb) { cb.checked = cb.value === day; });
        }
      }
    };
    repeatSelect.addEventListener("change", function () { syncRepeatControls(true); });
    if (scheduledInput) {
      scheduledInput.addEventListener("change", function () {
        if (repeatSelect.value === "weekly") {
          var checked = repeatCheckboxes.filter(function (cb) { return cb.checked; });
          if (checked.length <= 1) {
            var day = defaultRepeatWeekday();
            repeatCheckboxes.forEach(function (cb) { cb.checked = cb.value === day; });
          }
        }
      });
    }
    syncRepeatControls(false);
  }

  // ---------------------------------------------------------------- appearance theme editor
  // Live preview ported from Trackpocket's shared/theme.js three-colour engine.

  function themeNormalizeHex(value) {
    if (typeof value !== "string") return null;
    var v = value.trim();
    if (v.charAt(0) !== "#") v = "#" + v;
    if (/^#[0-9a-f]{3}$/i.test(v)) {
      v = "#" + v.slice(1).split("").map(function (c) { return c + c; }).join("");
    }
    return /^#[0-9a-f]{6}$/i.test(v) ? v.toLowerCase() : null;
  }
  function themeRgb(hex) {
    var v = themeNormalizeHex(hex) || "#000000";
    return { r: parseInt(v.slice(1, 3), 16), g: parseInt(v.slice(3, 5), 16), b: parseInt(v.slice(5, 7), 16) };
  }
  function themeMix(a, b, amount) {
    var t = Math.max(0, Math.min(1, Number(amount) || 0));
    var x = themeRgb(a), y = themeRgb(b);
    return "#" + ["r", "g", "b"].map(function (k) {
      var n = Math.max(0, Math.min(255, Math.round(x[k] + (y[k] - x[k]) * t)));
      return n.toString(16).padStart(2, "0");
    }).join("");
  }
  function themeLum(hex) {
    var c = themeRgb(hex);
    function ch(v) { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }
    return 0.2126 * ch(c.r) + 0.7152 * ch(c.g) + 0.0722 * ch(c.b);
  }
  function themeContrast(a, b) {
    var la = themeLum(a), lb = themeLum(b);
    return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
  }
  function themeReadableOn(bg) {
    return themeContrast(bg, "#f7faf8") >= themeContrast(bg, "#0b0f0d") ? "#f7faf8" : "#0b0f0d";
  }
  function themeEnsureContrast(fg, bg, target) {
    var color = themeNormalizeHex(fg), background = themeNormalizeHex(bg);
    if (!color || !background) return fg;
    if (themeContrast(color, background) >= target) return color;
    var direction = themeReadableOn(background);
    for (var step = 1; step <= 20; step++) {
      color = themeMix(fg, direction, step / 20);
      if (themeContrast(color, background) >= target) return color;
    }
    return direction;
  }
  function themeTokens(theme) {
    var main = themeNormalizeHex(theme.main) || "#1b1e1d";
    var accent = themeNormalizeHex(theme.accent) || "#10b981";
    var action = themeNormalizeHex(theme.action) || "#f59e0b";
    var light = themeLum(main) > 0.42;
    var direction = light ? "#101312" : "#ffffff";
    var text = themeMix(direction, main, light ? 0.08 : 0.06);
    var surface = themeMix(main, direction, light ? 0.035 : 0.045);
    var surface2 = themeMix(main, direction, light ? 0.065 : 0.075);
    var surface3 = themeMix(main, direction, light ? 0.1 : 0.11);
    var muted = themeMix(text, main, 0.5);
    var faint = themeMix(text, main, 0.67);
    var line = themeMix(main, direction, light ? 0.1 : 0.105);
    var lineStrong = themeMix(main, direction, light ? 0.16 : 0.17);
    var accentInk = themeEnsureContrast(accent, main, 4.5);
    var actionInk = themeEnsureContrast(action, main, 3.2);
    var danger = light ? "#b42318" : "#f87171";
    return {
      "bg": main,
      "surface": surface,
      "surface-2": surface2,
      "surface-3": surface3,
      "text": text,
      "muted": muted,
      "faint": faint,
      "line": line,
      "line-strong": lineStrong,
      "accent": accent,
      "accent-ink": accentInk,
      "accent-soft": themeMix(accent, main, light ? 0.88 : 0.86),
      "accent-dim": themeMix(accent, main, 0.58),
      "on-accent": themeReadableOn(accent),
      "action": action,
      "action-ink": actionInk,
      "action-soft": themeMix(action, main, light ? 0.88 : 0.86),
      "action-dim": themeMix(action, main, 0.58),
      "on-action": themeReadableOn(action),
      "danger": danger,
      "danger-soft": themeMix(danger, main, light ? 0.88 : 0.85)
    };
  }

  var themeForm = document.querySelector("[data-theme-form]");
  if (themeForm) {
    var themePreview = document.querySelector("[data-theme-preview]");
    var presetInputs = Array.prototype.slice.call(themeForm.querySelectorAll('input[name="preset"]'));
    var mainInput = themeForm.querySelector("[data-color-main]");
    var accentInput = themeForm.querySelector("[data-color-accent]");
    var actionInput = themeForm.querySelector("[data-color-action]");
    var customPresetInput = themeForm.querySelector("[data-custom-preset]");
    var customBars = themeForm.querySelector(".preset-bars--custom");
    var colorLabels = {
      main: themeForm.querySelector("[data-color-main-label]"),
      accent: themeForm.querySelector("[data-color-accent-label]"),
      action: themeForm.querySelector("[data-color-action-label]")
    };

    var selectedPreset = function () {
      return presetInputs.find(function (input) { return input.checked; }) || presetInputs[0] || null;
    };
    var updateColorLabels = function () {
      if (colorLabels.main && mainInput) colorLabels.main.textContent = mainInput.value;
      if (colorLabels.accent && accentInput) colorLabels.accent.textContent = accentInput.value;
      if (colorLabels.action && actionInput) colorLabels.action.textContent = actionInput.value;
    };
    var updateCustomBars = function () {
      if (!customBars || !mainInput || !accentInput || !actionInput) return;
      var bars = customBars.querySelectorAll("span");
      if (bars[0]) bars[0].style.background = mainInput.value;
      if (bars[1]) bars[1].style.background = accentInput.value;
      if (bars[2]) bars[2].style.background = actionInput.value;
    };
    var updateThemePreview = function () {
      updateColorLabels();
      updateCustomBars();
      if (!themePreview || !mainInput || !accentInput || !actionInput) return;
      var preset = selectedPreset();
      var tokens = themeTokens({
        preset: preset ? preset.value : "custom",
        main: mainInput.value,
        accent: accentInput.value,
        action: actionInput.value
      });
      Object.keys(tokens).forEach(function (key) {
        themePreview.style.setProperty("--" + key, tokens[key]);
      });
      themePreview.style.backgroundColor = tokens.bg;
    };

    presetInputs.forEach(function (input) {
      input.addEventListener("change", function () {
        if (input.value !== "custom" && mainInput && accentInput && actionInput) {
          mainInput.value = input.dataset.main;
          accentInput.value = input.dataset.accent;
          actionInput.value = input.dataset.action;
        }
        updateThemePreview();
      });
    });
    [mainInput, accentInput, actionInput].forEach(function (input) {
      if (!input) return;
      input.addEventListener("input", function () {
        if (customPresetInput) customPresetInput.checked = true;
        updateThemePreview();
      });
    });
    updateThemePreview();
  }
})();
