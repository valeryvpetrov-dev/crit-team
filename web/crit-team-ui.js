'use strict';

// Shared by the review shell and Inbox. Only the host chooses tags, classes
// and actions. Plugin strings are text, including when they look like markup.
window.crit = window.crit || {};
window.crit.teamUI = (() => {
  function element(tag, text, className) {
    const node = document.createElement(tag);
    if (text != null) node.textContent = text;
    if (className) node.className = className;
    return node;
  }

  function button(label, classes = 'btn btn-sm') {
    const node = element('button', label, classes);
    node.type = 'button';
    return node;
  }

  function badge(count) {
    return element('span', count, 'comments-panel-count-badge');
  }

  function divider(title, count) {
    const heading = element('h3', title, 'crit-story-divider');
    if (count != null) heading.append(badge(count));
    return heading;
  }

  function dialog(label, classes) {
    const modal = element('dialog', null, 'crit-team-dialog ' + classes);
    modal.setAttribute('aria-label', label);
    modal.addEventListener('keydown', event => event.stopPropagation());
    modal.addEventListener('close', () => modal.remove(), {once: true});
    return modal;
  }

  function confirmAction(title, description, label, destructive = false) {
    const modal = dialog(title, 'confirm-dialog');
    const actions = element('div', null, 'confirm-actions-row');
    const cancel = button(window.crit.i18n.t('Cancel', 'Отмена'), 'btn');
    const accept = button(label, destructive ? 'btn btn-danger' : 'btn btn-primary');
    cancel.autofocus = true;
    cancel.addEventListener('click', () => modal.close());
    accept.addEventListener('click', () => modal.close('accept'));
    actions.append(cancel, accept);
    modal.append(element('h3', title), element('p', description), actions);
    document.body.append(modal);
    return new Promise(resolve => {
      modal.addEventListener('close', () => resolve(modal.returnValue === 'accept'), {once: true});
      modal.showModal();
    });
  }

  return Object.freeze({element, button, badge, divider, dialog, confirmAction});
})();

// The installed host supplies one preference across isolated review origins.
// Other hosts use Crit's settings. The playground scopes them to one tab.
window.crit.i18n = (() => {
  const languages = new Map([['en', 'English'], ['ru', 'Русский']]);
  function read() {
    try {
      const match = document.cookie.match(/(?:^|;\s*)crit-settings=([^;]*)/);
      const data = match && JSON.parse(decodeURIComponent(match[1]));
      if (data && typeof data === 'object' && !Array.isArray(data)) return data;
    } catch { /* Missing or blocked cookie. */ }
    return {};
  }
  const profile = typeof document !== 'undefined' && document.documentElement?.dataset?.critLanguage;
  const preference = profile || read().language;
  const language = languages.has(preference) ? preference : 'en';
  const t = (en, ru) => language === 'ru' && ru != null ? ru : en;
  if (typeof document !== 'undefined' && document.documentElement) document.documentElement.lang = language;

  function picker(compact = false, authorize) {
    const {element} = window.crit.teamUI;
    const select = element('select', null, 'settings-select crit-language');
    const label = t('Language', 'Язык');
    select.title = label;
    select.setAttribute('aria-label', label);
    for (const [code, name] of languages) {
      const option = element('option', compact ? code.toUpperCase() : name);
      option.value = code;
      option.lang = code;
      option.title = name;
      option.setAttribute('aria-label', name);
      select.append(option);
    }
    select.value = language;
    select.addEventListener('change', async () => {
      const choice = select.value;
      select.value = language;
      if (!languages.has(choice) || choice === language || select.disabled) return;
      select.disabled = true;
      const error = message => {
        let node = select.parentNode.querySelector('.crit-language-error');
        if (!node) {
          node = element('span', '', 'crit-language-error');
          node.setAttribute('role', 'alert');
          select.after(node);
        }
        node.textContent = message;
      };
      try {
        if ((window.crit.canChangeLanguage && !window.crit.canChangeLanguage()) ||
            (window.crit.team?.drain && !await window.crit.team.drain())) {
          error(t('Save or discard your draft first.', 'Сначала сохрани или отмени черновик.'));
          return;
        }
        if (profile) {
          const headers = {'Content-Type':'application/json'};
          if (authorize) headers.Authorization = authorize();
          const response = await fetch('/api/team/language', {
            method:'POST', headers, body:JSON.stringify(choice), redirect:'error',
          });
          if (response.status !== 204) throw new Error('Storage unavailable');
        } else {
          const data = {...read(), language:choice};
          document.cookie = 'crit-settings=' + encodeURIComponent(JSON.stringify(data)) +
            '; path=/; max-age=31536000; SameSite=Strict';
          if (read().language !== choice) throw new Error('Storage unavailable');
        }
        select.value = choice;
        location.reload();
      } catch {
        error(t('Could not save language.', 'Не удалось сохранить язык.'));
      } finally {
        select.disabled = false;
      }
    });
    return select;
  }
  // The host calls this on its static shell before loading review data, and
  // on the built-in settings controls. Never walk review or plugin content.
  const labels = {
    'Story': 'Обзор',
    'Diff': 'Изменения',
    'Split': 'Рядом',
    'Unified': 'Вместе',
    'Settings': 'Настройки',
    'Close': 'Закрыть',
    'All': 'Все',
    'Branch': 'Ветка',
    'Staged': 'В индексе',
    'Unstaged': 'Вне индекса',
    'Open': 'Открытые',
    'Resolved': 'Решённые',
    'Expand all': 'Развернуть всё',
    'Approve': 'Одобрить',
    'Build guide': 'Создать обзор',
    'Discussed in chat': 'Обсудили в чате',
    'Comment templates': 'Шаблоны комментариев',
    'Shortcuts': 'Горячие клавиши',
    'Updates': 'Обновления',
    'About': 'О программе',
    'Show story view': 'Показать обзор',
    'Show diff view': 'Показать изменения',
    'Split diff': 'Показать рядом',
    'Unified diff': 'Показать вместе',
    'Toggle comments panel': 'Показать или скрыть комментарии',
    'Previous comment': 'Предыдущий комментарий',
    'Next comment': 'Следующий комментарий',
    'Comments': 'Комментарии',
    'Close comments panel': 'Закрыть панель комментариев',
    'Back to editing': 'Вернуться к редактированию',
    'Back to review': 'Вернуться к ревью',
    'Go back': 'Назад',
    'Display': 'Внешний вид',
    'Theme': 'Тема',
    'Light theme': 'Светлая тема',
    'Dark theme': 'Тёмная тема',
    'System theme': 'Как в системе',
    'Code font': 'Шрифт кода',
    'Custom font-family': 'Свой шрифт',
    'Custom…': 'Свой…',
    'Line numbers': 'Номера строк',
    'On': 'Вкл.',
    'Off': 'Выкл.',
    'Light theme (UI + code)': 'Светлая тема интерфейса и кода',
    'Dark theme (UI + code)': 'Тёмная тема интерфейса и кода',
    'Syntax contrast': 'Контраст подсветки',
    'Theme default': 'Как в теме',
    'Increased': 'Повышенный',
    'Long code lines': 'Длинные строки',
    'Horizontal scrolling': 'Прокрутка по горизонтали',
    'Wrap lines': 'Переносить',
    'Inline diff highlighting': 'Подсветка изменений в строке',
    'Words (alternate)': 'По словам (вариант 2)',
    'Words': 'По словам',
    'Characters': 'По символам',
    'Change indicators': 'Индикаторы изменений',
    'Bars': 'Полосы',
    'Classic': 'Классические',
    'Content Width': 'Ширина',
    'Hide resolved comments': 'Скрыть решённые комментарии',
    'Use custom CSS': 'Свой CSS',
    'Ignore whitespace': 'Игнорировать пробелы',
    'Copy prompt on finish': 'Копировать запрос при завершении',
    'Selection toolbar': 'Панель выделения',
    'Enable selection toolbar': 'Показывать панель выделения',
    'Toolbar position': 'Положение панели',
    'Button style': 'Вид кнопок',
    'Hide Comment shortcut': 'Скрыть кнопку комментария',
    'Hide comment templates': 'Скрыть шаблоны комментариев',
    'Configuration': 'Конфигурация',
    'Default': 'По умолчанию',
    'Compact': 'Компактно',
    'Wide': 'Широко',
    'Copy': 'Копировать',
    'Top': 'Сверху',
    'Bottom': 'Снизу',
    'Cancel': 'Отмена',
    'Save': 'Сохранить',
    'Files': 'Файлы',
    'All changes': 'Все изменения',
    'Committed changes': 'Изменения в коммитах',
    'Staged changes': 'Изменения в индексе',
    'Unstaged changes': 'Изменения вне индекса'
  };
  function chrome(root) {
    if (language !== 'ru') return;
    const controls = 'button, .settings-display-label, .settings-section-label, .comments-panel-title, .settings-select option[value]';
    for (const node of root.querySelectorAll(controls)) {
      if (node.closest('#lightPaletteSelect, #darkPaletteSelect, #codeFontSelect')) continue;
      for (const child of node.childNodes) {
        if (child.nodeType !== 3) continue;
        const key = child.data.trim();
        if (Object.hasOwn(labels, key)) child.data = child.data.replace(key, labels[key]);
      }
      for (const attr of ['title','aria-label']) {
        const key = node.getAttribute(attr);
        if (Object.hasOwn(labels, key)) node.setAttribute(attr, labels[key]);
      }
    }
  }
  return Object.freeze({language, t, picker, chrome});
})();
