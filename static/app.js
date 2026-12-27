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
})();
