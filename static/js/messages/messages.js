(function () {
    if (window.wempotexiaMessagesLoaded) return;
    window.wempotexiaMessagesLoaded = true;

    const api = '/api/v1/messages';
    const avatarFallback = '/static/useful/temp/pfp.png';
    const clock = new Intl.DateTimeFormat(undefined, {hour: 'numeric', minute: '2-digit'});
    const shortDate = new Intl.DateTimeFormat(undefined, {month: 'short', day: 'numeric'});
    const longDate = new Intl.DateTimeFormat(undefined, {dateStyle: 'long'});
    const mounted = new WeakMap();
    const notificationCopy = new Map([
        ['forum_reply', ['Forum reply', 'replied to your thread.']],
        ['friend_request', ['Friend request', 'sent you a friend request!']],
        ['message', ['New message', 'sent you a message.']],
        ['follow', ['New follower', 'followed you.']],
        ['trade_offer', ['Trade offer', 'sent you a trade offer.']],
        ['trade_complete', ['Trade completed', 'accepted your trade offer.']],
    ]);
    let liveNavbar;

    function createNotifications(signal) {
        const element = document.createElement('div');
        element.className = 'site-notifications';
        element.setAttribute('role', 'region');
        element.setAttribute('aria-label', 'Notifications');
        element.setAttribute('aria-live', 'polite');
        element.setAttribute('aria-relevant', 'additions');

        const active = new Map();
        const pending = [];
        const observer = new IntersectionObserver(entries => {
            for (const entry of entries) {
                const state = active.get(entry.target);
                if (!state) continue;
                state.inView = entry.intersectionRatio >= 0.99;
                updateTimer(entry.target, state);
            }
        }, {threshold: 0.99});

        function pauseTimer(state) {
            if (state.timer === null) return;
            clearTimeout(state.timer);
            state.remaining = Math.max(0, state.remaining - (performance.now() - state.shownAt));
            state.timer = null;
        }

        function isShown(toast, state) {
            return state.entered && state.inView && toast.isConnected && !document.hidden;
        }

        function updateTimer(toast, state) {
            if (!isShown(toast, state)) {
                pauseTimer(state);
                return;
            }
            if (state.timer !== null) return;
            state.shownAt = performance.now();
            state.timer = setTimeout(() => {
                if (isShown(toast, state)) dismiss(toast);
                else pauseTimer(state);
            }, state.remaining);
        }

        function dismiss(toast) {
            const state = active.get(toast);
            if (!state) return;
            pauseTimer(state);
            observer.unobserve(toast);
            active.delete(toast);
            toast.remove();
            showPending();
        }

        function showPending() {
            while (element.isConnected && !document.hidden && active.size < 3 && pending.length) {
                const toast = pending.shift();
                const state = {entered: false, inView: false, remaining: 5000, shownAt: 0, timer: null};
                active.set(toast, state);
                toast.querySelector('button').addEventListener('click', () => dismiss(toast));
                toast.classList.add('entering');
                element.append(toast);
                element.scrollTop = element.scrollHeight;
                observer.observe(toast);
                window.htmx?.process(toast);

                const entrance = toast.getAnimations().find(animation => animation.animationName === 'site-notification-enter');
                const finishEntrance = () => {
                    if (!active.has(toast)) return;
                    toast.classList.remove('entering');
                    state.entered = true;
                    updateTimer(toast, state);
                };
                if (entrance) entrance.finished.then(finishEntrance, finishEntrance);
                else finishEntrance();
            }
        }

        function detach() {
            element.remove();
            observer.disconnect();
            observer.takeRecords();
            for (const state of active.values()) {
                state.inView = false;
                pauseTimer(state);
            }
        }

        function attach(template) {
            if (!template || element.nextElementSibling === template) return;
            detach();
            template.before(element);
            for (const toast of active.keys()) observer.observe(toast);
            showPending();
        }

        document.addEventListener('visibilitychange', () => {
            for (const [toast, state] of active) updateTimer(toast, state);
            showPending();
        }, {signal});
        signal.addEventListener('abort', () => {
            detach();
            active.clear();
            pending.length = 0;
        }, {once: true});

        return {
            attach,
            detach,
            enqueue(toast) {
                pending.push(toast);
                showPending();
            },
        };
    }

    function notificationToast(title, text) {
        const template = document.getElementById('siteNotification');
        if (!template) return null;
        const toast = template.content.firstElementChild.cloneNode(true);
        toast.querySelector('.site-notification-title').textContent = title;
        toast.querySelector('.site-notification-text').textContent = text;
        return toast;
    }

    function showNotification(live, raw) {
        let event;
        try {
            event = JSON.parse(raw);
        } catch {
            return;
        }
        const copy = notificationCopy.get(event?.type);
        if (!copy || Number(document.querySelector('[data-navbar-user]')?.dataset.navbarUser) !== live.user) return;
        if (!Number.isSafeInteger(event.actorId) || event.actorId <= 0 || typeof event.username !== 'string' ||
            typeof event.path !== 'string' || !event.path.startsWith('/') || event.path.startsWith('//') || event.path.includes('\\')) return;

        const toast = notificationToast(copy[0], event.username + ' ' + copy[1]);
        if (!toast) return;
        const link = toast.querySelector('a');
        const avatar = toast.querySelector('img');
        link.href = event.path;
        avatar.addEventListener('error', () => { avatar.src = avatarFallback; }, {once: true});
        avatar.src = '/api/v1/avatar/headshot/' + event.actorId + '.png';
        live.notifications.enqueue(toast);
    }

    function showDailyReward(live, reward) {
        const navbar = document.querySelector('[data-navbar-user]');
        if (reward.userId !== live.user || Number(navbar?.dataset.navbarUser) !== live.user) return;

        const toast = notificationToast('Daily Reward', `Added ${reward.tickets} Tickets and ${reward.vertices} Vertices.`);
        if (!toast) return;
        toast.classList.add('site-notification-reward');
        toast.querySelector('a').removeAttribute('href');
        toast.querySelector('img').src = '/static/useful/icons/gift.svg';
        live.notifications.enqueue(toast);
        for (const [currency, balance] of [['vertices', reward.bucks], ['tickets', reward.bits]]) {
            for (const count of document.querySelectorAll(`[data-currency-balance="${currency}"]`)) {
                count.textContent = balance;
            }
        }
    }

    function renderNavbar(navbar, counts) {
        for (const [selector, count] of [
            ['[data-message-count]', counts.unreadMessages],
            ['[data-friend-count]', counts.pendingFriendRequests],
        ]) {
            const badge = navbar.querySelector(selector);
            if (badge && Number.isInteger(count)) badge.textContent = count;
        }
        if (Number.isInteger(counts.pendingTrades)) {
            for (const badge of document.querySelectorAll('[data-trade-count]')) {
                badge.textContent = counts.pendingTrades;
                badge.hidden = counts.pendingTrades === 0;
            }
        }
    }

    function startNavbar(user) {
        const lifecycle = new AbortController();
        const {signal} = lifecycle;
        const notifications = createNotifications(signal);
        const live = {user, counts: {}, notifications};
        let reconnect;
        let reconnectDelay = 1000;
        let refreshing = false;
        let needsRefresh = false;
        let refreshedAt = 0;

        async function claimDailyReward(navbar) {
            const csrf = navbar.dataset.dailyRewardCsrf;
            if (document.hidden || !csrf || !document.getElementById('siteNotification')) return;
            const response = await fetch('/api/v1/daily-reward/notice', {
                method: 'POST', body: new URLSearchParams({csrf}), signal,
            });
            if (response.status !== 200 || signal.aborted) return;
            const reward = await response.json();
            if (!signal.aborted) showDailyReward(live, reward);
        }

        async function refreshCounts() {
            needsRefresh = true;
            if (refreshing || signal.aborted) return;
            refreshing = true;
            while (needsRefresh && !signal.aborted) {
                needsRefresh = false;
                try {
                    const response = await fetch('/api/v1/navbar-counts', {signal, cache: 'no-store'});
                    if (signal.aborted) return;
                    if (response.status === 401) {
                        stopNavbar();
                        return;
                    }
                    if (!response.ok) continue;
                    const counts = await response.json();
                    if (signal.aborted) return;
                    if (counts.userId !== user) {
                        stopNavbar();
                        return;
                    }
                    refreshedAt = Date.now();
                    live.counts = counts;
                    const navbar = document.querySelector('[data-navbar-user]');
                    if (Number(navbar?.dataset.navbarUser) === user) {
                        renderNavbar(navbar, counts);
                        if (counts.dailyRewardPending) await claimDailyReward(navbar);
                    }
                } catch {
                }
            }
            refreshing = false;
        }

        function connect() {
            const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
            const socket = new WebSocket(protocol + '//' + location.host + '/ws/messages');
            live.socket = socket;
            socket.addEventListener('open', () => {
                reconnectDelay = 1000;
            }, {signal});
            socket.addEventListener('message', event => {
                if (event.data === 'update') {
                    refreshCounts();
                    document.dispatchEvent(new Event('wempotexia:messages-update'));
                } else {
                    showNotification(live, event.data);
                }
            }, {signal});
            socket.addEventListener('close', () => {
                reconnect = setTimeout(connect, reconnectDelay);
                reconnectDelay = Math.min(15000, reconnectDelay * 2);
            }, {signal});
        }

        const poll = setInterval(() => {
            const maxAge = live.socket.readyState === WebSocket.OPEN ? 60000 : 15000;
            if (!document.hidden && Date.now() - refreshedAt >= maxAge) refreshCounts();
        }, 15000);
        document.addEventListener('visibilitychange', () => {
            if (!document.hidden) refreshCounts();
        }, {signal});
        document.addEventListener('htmx:beforeHistorySave', () => {
            const template = document.getElementById('siteNotification');
            notifications.detach();
            queueMicrotask(() => {
                if (!signal.aborted && template?.isConnected) notifications.attach(template);
            });
        }, {signal});

        live.refreshCounts = refreshCounts;
        live.stop = () => {
            lifecycle.abort();
            clearInterval(poll);
            clearTimeout(reconnect);
            live.socket.close();
        };
        connect();
        return live;
    }

    function stopNavbar() {
        liveNavbar?.stop();
        liveNavbar = undefined;
    }

    function messageDate(time, full) {
        const date = new Date(time);
        const today = new Date();
        if (date.toDateString() === today.toDateString()) return full ? 'Today' : clock.format(date);
        const yesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 1);
        if (date.toDateString() === yesterday.toDateString()) return 'Yesterday';
        return (full || date.getFullYear() !== today.getFullYear() ? longDate : shortDate).format(date);
    }

    function setAvatar(img, id) {
        img.onerror = () => {
            img.onerror = null;
            img.src = avatarFallback;
        };
        img.src = '/api/v1/avatar/headshot/' + id + '.png';
    }

    function chatPath(id, group) {
        return (group ? '/groups/' : '/') + id;
    }

    function conversationPath(item) {
        return item.archived ? '/archived/' + item.id : chatPath(item.id, item.group);
    }

    function matchingContact(contact, query) {
        return contact.displayName.toLowerCase().includes(query)
            || Boolean(contact.username?.toLowerCase().includes(query.replace(/^@/, '')));
    }

    function clientKey() {
        return Array.from(crypto.getRandomValues(new Uint8Array(16)),
            byte => byte.toString(16).padStart(2, '0')).join('');
    }

    function memberCount(count) {
        return count + (count === 1 ? ' member' : ' members');
    }

    function mount(root) {
        const lifecycle = new AbortController();
        const {signal} = lifecycle;
        const user = Number(root.dataset.user);
        const limit = Number(root.dataset.limit);
        const groupLimit = Number(root.dataset.groupLimit);
        const groupNameLimit = Number(root.dataset.groupNameLimit);
        const mobile = window.matchMedia('(max-width: 700px)');
        const elements = {};
        const names = ['search', 'list', 'list-state', 'browse', 'idle', 'thread', 'back', 'profile', 'name',
            'username', 'scroll', 'older', 'log', 'history-state', 'jump', 'composer', 'error', 'input', 'send',
            'readonly', 'row', 'bubble', 'new-group', 'group-header', 'group-title', 'members-button',
            'group-dialog', 'group-form', 'group-name', 'group-search', 'group-count', 'group-friends',
            'group-error', 'group-cancel', 'group-create', 'member-row', 'members-dialog', 'members-list',
            'members-error', 'members-close', 'leave-group', 'archive-header', 'archive-title'];
        for (const name of names) elements[name] = root.querySelector('[data-msg-' + name + ']');
        const tabs = Array.from(root.querySelectorAll('[data-msg-tab]'));
        const archiveTab = tabs.find(button => button.dataset.msgTab === 'archived');
        const avatar = elements.profile.querySelector('img');
        const drafts = new Map();
        const selectedFriends = new Set();
        const seenGroups = new Set();
        let sending = false;
        let retryAt = 0;
        let retryTimer;
        let creating = false;
        let groupKey = '';
        let pickerKey;
        let inbox;
        let tab = 'chats';
        let active;
        let openingError = '';
        let listKey;
        let syncedAt = 0;
        let syncing = false;
        let needsSync = false;
        elements.input.maxLength = limit * 2;
        elements['group-name'].maxLength = groupNameLimit * 2;

        async function request(path, fields) {
            const options = {signal, cache: 'no-store'};
            if (fields) {
                options.method = 'POST';
                options.body = new URLSearchParams({...fields, csrf: root.dataset.csrf});
            }
            const response = await fetch(api + path, options);
            if (response.status === 204) return;
            if (response.status === 401) {
                location.assign('/login?next=' + encodeURIComponent(location.pathname));
                throw new Error('Log in again to view your messages.');
            }
            const data = await response.json().catch(() => null);
            if (!response.ok || !data) {
                const error = new Error(data?.error || 'Couldn’t load messages. Try again.');
                error.status = response.status;
                error.retryAfter = Number(response.headers.get('Retry-After'));
                throw error;
            }
            return data;
        }

        function renderList() {
            const friends = tab === 'friends';
            const archived = tab === 'archived';
            const all = friends ? inbox?.contacts : archived ? inbox?.archived : inbox?.conversations;
            const query = elements.search.value.trim().toLowerCase();
            const items = (all || []).filter(item => matchingContact(item, query));
            const key = JSON.stringify([tab, query, openingError, Boolean(inbox), items]);
            if (key === listKey) return;
            listKey = key;
            const focus = elements.list.contains(document.activeElement) ? document.activeElement.dataset.msgPath : '';
            const rows = new Map(Array.from(elements.list.children, row => [row.dataset.msgPath, row]));
            let nextRow = elements.list.firstElementChild;
            let enteringGroups = 0;
            for (const item of items) {
                const path = conversationPath(item);
                let row = rows.get(path);
                if (!row) {
                    row = elements.row.content.firstElementChild.cloneNode(true);
                    row.href = '/messages' + path;
                    row.dataset.msgPath = path;
                    if (path === active?.path) row.setAttribute('aria-current', 'true');
                    const headshot = row.querySelector('img');
                    if (item.archived) {
                        headshot.parentElement.hidden = true;
                        row.querySelector('[data-msg-archive-icon]').hidden = false;
                    } else if (item.group) {
                        headshot.parentElement.hidden = true;
                        row.querySelector('.msg-group-icon').hidden = false;
                        if (!seenGroups.has(path)) {
                            seenGroups.add(path);
                            if (!query && enteringGroups < 4) {
                                row.classList.add('msg-group-entering');
                                row.style.setProperty('--msg-enter-delay', enteringGroups++ * 35 + 'ms');
                            }
                        }
                    } else {
                        row.dataset.msgPeer = item.id;
                        setAvatar(headshot, item.id);
                    }
                }
                rows.delete(path);
                row.querySelector('.frndn').textContent = item.displayName;
                const detail = row.querySelector('.frnun');
                if (friends) detail.textContent = '@' + item.username;
                else if (item.latest.id) {
                    const sender = item.latest.senderId === user ? 'You' : item.latest.senderName;
                    detail.textContent = (sender ? sender + ': ' : '') + item.latest.body.replace(/\s+/g, ' ');
                } else detail.textContent = memberCount(item.memberCount);
                const time = row.querySelector('time');
                time.hidden = friends;
                if (!friends) {
                    const timestamp = item.updatedAt || item.latest.createdAt;
                    time.textContent = messageDate(timestamp, false);
                    time.dateTime = new Date(timestamp).toISOString();
                }
                const unread = !friends && item.unread;
                row.toggleAttribute('data-unread', unread);
                row.querySelector('.msg-unread').hidden = !unread;
                if (row === nextRow) nextRow = row.nextElementSibling;
                else elements.list.insertBefore(row, nextRow);
            }
            for (const row of rows.values()) row.remove();
            if (focus && document.activeElement.dataset.msgPath !== focus) {
                elements.list.querySelector('[data-msg-path="' + focus + '"]')?.focus({preventScroll: true});
            }
            const label = friends ? 'friends' : archived ? 'archived messages' : 'chats';
            const state = !inbox ? openingError || 'Loading ' + label + '…'
                : query ? 'No matching ' + label + '.'
                : archived ? 'No archived messages.' : 'No ' + label + ' yet.';
            elements['list-state'].textContent = state;
            elements['list-state'].hidden = items.length > 0;
            elements.browse.hidden = tab !== 'chats' || !inbox || Boolean(query) || items.length > 0;
        }

        function setTab(next) {
            tab = next;
            for (const button of tabs) {
                const selected = button.dataset.msgTab === tab;
                button.classList.toggle('active', selected);
                button.setAttribute('aria-pressed', String(selected));
            }
            const label = tab === 'friends' ? 'Friends' : tab === 'archived' ? 'Archived messages' : 'Chats';
            elements.list.setAttribute('aria-label', label);
            elements.search.setAttribute('aria-label', 'Search ' + label.toLowerCase());
            elements.search.placeholder = 'Search ' + label.toLowerCase();
            elements.back.setAttribute('aria-label', 'Back to ' + label.toLowerCase());
            elements['new-group'].hidden = tab === 'archived';
            elements.search.value = '';
            elements.list.scrollTop = 0;
            renderList();
        }

        function historyState(text) {
            elements['history-state'].textContent = text;
            elements['history-state'].hidden = !text;
        }

        function sendError(text) {
            elements.error.textContent = text;
            elements.error.hidden = !text;
        }

        function updateSend() {
            elements.send.disabled = !active?.canSend || sending || Date.now() < retryAt || !elements.input.value.trim();
        }

        function updateComposer(chat, canSend) {
            chat.canSend = canSend;
            elements.composer.hidden = !chat.loaded || !canSend;
            elements.readonly.hidden = !chat.loaded || canSend;
            elements.readonly.textContent = chat.archived ? 'Archived messages are read-only.' : 'You can only message friends.';
            updateSend();
        }

        function showContact(chat, contact) {
            if (avatar.dataset.user !== String(contact.id)) {
                setAvatar(avatar, contact.id);
                avatar.dataset.user = contact.id;
            }
            elements.profile.href = '/user/' + contact.id;
            elements.profile.hidden = false;
            elements.name.textContent = contact.displayName;
            elements.username.textContent = '@' + contact.username;
            updateComposer(chat, contact.canSend);
        }

        function showGroup(chat, group) {
            elements['group-title'].textContent = group.name;
            elements['group-header'].hidden = false;
            elements['members-button'].textContent = memberCount(group.members?.length ?? group.memberCount);
            elements['members-button'].disabled = !group.members;
            if (group.members && JSON.stringify(chat.members) !== JSON.stringify(group.members)) {
                chat.members = group.members;
                if (elements['members-dialog'].open) renderMembers();
            }
            updateComposer(chat, true);
        }

        function showArchive(chat, title) {
            elements['archive-title'].textContent = title;
            elements['archive-header'].hidden = false;
            updateComposer(chat, false);
        }

        function open(path, focus) {
            if (active?.path === path) return;
            active = path ? {
                path, group: path.startsWith('/groups/'), archived: path.startsWith('/archived/'),
                first: 0, last: 0, incoming: 0, marked: 0,
            } : null;
            root.toggleAttribute('data-open', Boolean(path));
            elements.idle.hidden = Boolean(path);
            elements.thread.hidden = !path;
            elements.profile.hidden = true;
            elements['group-header'].hidden = true;
            elements['archive-header'].hidden = true;
            elements['members-dialog'].close();
            elements.composer.hidden = true;
            elements.readonly.hidden = true;
            elements.older.hidden = true;
            elements.older.disabled = false;
            elements.jump.hidden = true;
            elements.log.replaceChildren();
            elements.input.value = drafts.get(path)?.value || '';
            sendError('');
            historyState(path ? 'Loading messages…' : '');
            if (path) {
                const contact = inbox?.archived.find(item => conversationPath(item) === path)
                    || inbox?.conversations.find(item => conversationPath(item) === path)
                    || inbox?.contacts.find(item => conversationPath(item) === path);
                if (contact?.archived) showArchive(active, contact.title);
                else if (contact?.group) showGroup(active, contact);
                else if (contact) showContact(active, contact);
            }
            const previous = elements.list.querySelector('[aria-current]');
            previous?.removeAttribute('aria-current');
            previous?.classList.remove('msg-selecting');
            const selected = elements.list.querySelector('[data-msg-path="' + path + '"]');
            selected?.setAttribute('aria-current', 'true');
            selected?.classList.remove('msg-group-entering');
            selected?.classList.toggle('msg-selecting', focus);
            if (focus) history.replaceState(history.state, '', '/messages' + path);
            if (focus && path) (mobile.matches ? elements.back : elements.scroll).focus({preventScroll: true});
            if (focus && !path) elements.search.focus({preventScroll: true});
            sync();
        }

        function atBottom() {
            const scroll = elements.scroll;
            return scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight < 32;
        }

        function scrollToBottom() {
            elements.scroll.scrollTop = elements.scroll.scrollHeight;
            elements.jump.hidden = true;
        }

        function addMessages(chat, messages, prepend) {
            if (messages.length === 0) return;
            const list = elements.log;
            const entries = document.createDocumentFragment();
            const firstAnimated = Math.max(0, messages.length - 4);
            let previousDay = prepend ? '' : list.lastElementChild?.dataset.day;
            for (const [index, message] of messages.entries()) {
                const created = new Date(message.createdAt);
                const day = created.toDateString();
                if (previousDay !== day) {
                    const separator = document.createElement('li');
                    separator.className = 'msg-day';
                    separator.textContent = messageDate(message.createdAt, true);
                    entries.append(separator);
                }
                previousDay = day;
                const entry = elements.bubble.content.firstElementChild.cloneNode(true);
                entry.dataset.day = day;
                const mine = message.senderId === user;
                entry.classList.toggle('mine', mine);
                const showSender = chat.group || chat.archived;
                const sender = showSender ? message.senderName : elements.name.textContent;
                if (showSender) {
                    entry.classList.add('group-message');
                    if (message.senderId > 0) {
                        const headshot = entry.querySelector('.msg-sender-avatar');
                        headshot.href = '/user/' + message.senderId;
                        headshot.setAttribute('aria-label', sender + "'s profile");
                        setAvatar(headshot.querySelector('img'), message.senderId);
                        headshot.hidden = false;
                    }
                    const label = entry.querySelector('.msg-sender-name');
                    label.textContent = sender;
                    label.hidden = false;
                }
                if (!prepend && index >= firstAnimated) {
                    entry.classList.add('msg-entering');
                    entry.style.setProperty('--msg-enter-delay', (index - firstAnimated) * 35 + 'ms');
                }
                entry.querySelector('.msg-body').textContent = message.body;
                const time = entry.querySelector('time');
                time.textContent = clock.format(created);
                time.dateTime = created.toISOString();
                if (!mine && message.senderId !== 0) {
                    const kind = chat.archived ? 'archived-message' : chat.group ? 'group-message' : 'message';
                    const flag = window.createReportFlag(kind, message.id);
                    if (flag) time.after(flag);
                }
                entry.setAttribute('aria-label', (mine ? 'You' : sender) + ', ' + time.textContent);
                if (!mine) chat.incoming = Math.max(chat.incoming, message.id);
                entries.append(entry);
            }
            if (prepend) {
                const scroll = elements.scroll;
                const anchor = list.firstElementChild?.nextElementSibling;
                const top = anchor?.getBoundingClientRect().top;
                if (anchor?.dataset.day === previousDay) list.firstElementChild.remove();
                list.prepend(entries);
                if (anchor) scroll.scrollTop += anchor.getBoundingClientRect().top - top;
                chat.first = messages[0].id;
            } else {
                if (!chat.first) chat.first = messages[0].id;
                chat.last = messages.at(-1).id;
                list.append(entries);
            }
        }

        async function markRead(chat) {
            if (!chat || chat.archived || chat.marking || chat.incoming <= chat.marked || document.hidden || !atBottom()) return;
            const through = chat.incoming;
            chat.marking = true;
            try {
                await request(chat.path + '/read', {through});
                chat.marked = through;
                sync();
            } catch {
            } finally {
                chat.marking = false;
            }
        }

        async function refreshChat(chat) {
            if (chat.archived && chat.loaded) return;
            try {
                let more;
                do {
                    const cursor = chat.last;
                    const data = await request(chat.path + (cursor ? '?after=' + cursor : ''));
                    if (signal.aborted || chat !== active) return;
                    const follow = !chat.loaded || atBottom() || chat.followNext;
                    const incoming = chat.incoming;
                    chat.loaded = true;
                    if (chat.archived) showArchive(chat, data.title);
                    else if (chat.group) showGroup(chat, data.group);
                    else showContact(chat, data.contact);
                    if (!cursor) elements.older.hidden = !data.more;
                    addMessages(chat, data.messages, false);
                    if (follow) scrollToBottom();
                    else if (incoming < chat.incoming) elements.jump.hidden = false;
                    if (data.messages.length) chat.followNext = false;
                    historyState(chat.last ? '' : 'No messages yet.');
                    more = cursor && data.more;
                } while (more);
                markRead(chat);
            } catch (error) {
                if (signal.aborted || chat !== active) return;
                if (error.status === 404) {
                    chat.canSend = false;
                    chat.last = chat.first = chat.incoming = 0;
                    elements.profile.hidden = true;
                    elements['group-header'].hidden = true;
                    elements['archive-header'].hidden = true;
                    elements['members-dialog'].close();
                    elements.log.replaceChildren();
                    elements.older.hidden = true;
                    elements.jump.hidden = true;
                    elements.composer.hidden = true;
                    elements.readonly.hidden = true;
                    historyState(error.message);
                } else if (!chat.loaded) {
                    historyState(error.message);
                }
            }
        }

        async function refreshInbox() {
            try {
                const data = await request('');
                if (signal.aborted) return;
                inbox = data;
                openingError = '';
                inbox.contacts.sort((a, b) => a.username.localeCompare(b.username));
                const groups = data.groups.map(group => ({...group, group: true, displayName: group.name}));
                inbox.conversations = data.conversations.concat(groups)
                    .sort((a, b) => (b.updatedAt || b.latest.createdAt) - (a.updatedAt || a.latest.createdAt));
                inbox.archived = (data.archived || []).map(thread => ({...thread, archived: true, displayName: thread.title}));
                archiveTab.hidden = inbox.archived.length === 0;
                if (archiveTab.hidden && tab === 'archived') setTab('chats');
                else if (!archiveTab.hidden && active?.archived && tab !== 'archived') setTab('archived');
                if (elements['group-dialog'].open) renderGroupFriends();
            } catch (error) {
                if (signal.aborted) return;
                openingError = error.message;
            }
            renderList();
        }

        async function sync() {
            needsSync = true;
            if (syncing || signal.aborted) return;
            syncing = true;
            while (needsSync && !signal.aborted) {
                needsSync = false;
                syncedAt = Date.now();
                await Promise.all([refreshInbox(), active && refreshChat(active)]);
            }
            syncing = false;
        }

        function dialogError(kind, text) {
            const error = elements[kind + '-error'];
            error.textContent = text;
            error.hidden = !text;
        }

        function memberRow(member) {
            const row = elements['member-row'].content.firstElementChild.cloneNode(true);
            setAvatar(row.querySelector('img'), member.id);
            row.querySelector('.frndn').textContent = member.displayName;
            row.querySelector('.frnun').textContent = '@' + member.username;
            return row;
        }

        function updateGroupForm() {
            const count = selectedFriends.size;
            const nameLength = Array.from(elements['group-name'].value.trim()).length;
            elements['group-count'].textContent = count + 1 + ' / ' + groupLimit + ' people';
            elements['group-create'].disabled = creating || count === 0 || nameLength === 0 || nameLength > groupNameLimit;
            elements['group-cancel'].disabled = creating;
            elements['group-name'].readOnly = creating;
            for (const checkbox of elements['group-friends'].querySelectorAll('input')) {
                checkbox.disabled = creating || (!checkbox.checked && count >= groupLimit - 1);
            }
        }

        function renderGroupFriends() {
            const query = elements['group-search'].value.trim().toLowerCase();
            const contacts = inbox?.contacts || [];
            const items = contacts.filter(item => matchingContact(item, query));
            const key = JSON.stringify([query, Boolean(inbox), items]);
            if (key === pickerKey) return;
            pickerKey = key;
            const available = new Set(contacts.map(contact => contact.id));
            for (const id of selectedFriends) {
                if (!available.has(id)) {
                    selectedFriends.delete(id);
                    groupKey = '';
                }
            }
            const list = document.createDocumentFragment();
            for (const item of items) {
                const label = document.createElement('label');
                const checkbox = document.createElement('input');
                checkbox.type = 'checkbox';
                checkbox.value = item.id;
                checkbox.checked = selectedFriends.has(item.id);
                label.append(memberRow(item), checkbox);
                list.append(label);
            }
            if (!items.length) {
                const empty = document.createElement('p');
                empty.className = 'frnemt msg-list-state';
                empty.textContent = !inbox ? 'Loading friends…' : query ? 'No matching friends.' : 'No friends yet.';
                list.append(empty);
            }
            elements['group-friends'].replaceChildren(list);
            updateGroupForm();
        }

        function renderMembers() {
            const list = document.createDocumentFragment();
            for (const member of active.members) {
                const link = document.createElement('a');
                link.href = '/user/' + member.id;
                link.append(memberRow(member));
                list.append(link);
            }
            elements['members-list'].replaceChildren(list);
        }

        elements['new-group'].addEventListener('click', () => {
            selectedFriends.clear();
            groupKey = '';
            pickerKey = undefined;
            elements['group-form'].reset();
            dialogError('group', '');
            renderGroupFriends();
            elements['group-dialog'].showModal();
        }, {signal});
        elements['group-search'].addEventListener('input', renderGroupFriends, {signal});
        elements['group-name'].addEventListener('input', () => {
            groupKey = '';
            dialogError('group', '');
            updateGroupForm();
        }, {signal});
        elements['group-friends'].addEventListener('change', event => {
            const checkbox = event.target;
            const id = Number(checkbox.value);
            if (checkbox.checked) selectedFriends.add(id);
            else selectedFriends.delete(id);
            groupKey = '';
            dialogError('group', '');
            updateGroupForm();
        }, {signal});
        elements['group-cancel'].addEventListener('click', () => elements['group-dialog'].close(), {signal});
        elements['group-dialog'].addEventListener('cancel', event => {
            if (creating) event.preventDefault();
        }, {signal});
        elements['group-form'].addEventListener('submit', async event => {
            event.preventDefault();
            if (elements['group-create'].disabled) return;
            creating = true;
            dialogError('group', '');
            updateGroupForm();
            try {
                groupKey ||= clientKey();
                const data = await request('/groups', {
                    name: elements['group-name'].value.trim(), members: [...selectedFriends].join(','), key: groupKey,
                });
                if (signal.aborted) return;
                elements['group-dialog'].close();
                setTab('chats');
                open(chatPath(data.id, true), true);
            } catch (error) {
                if (!signal.aborted) dialogError('group', error.message);
            } finally {
                creating = false;
                if (!signal.aborted) updateGroupForm();
            }
        }, {signal});
        elements['members-button'].addEventListener('click', () => {
            dialogError('members', '');
            renderMembers();
            elements['members-dialog'].showModal();
        }, {signal});
        elements['members-close'].addEventListener('click', () => elements['members-dialog'].close(), {signal});
        elements['leave-group'].addEventListener('click', async () => {
            const chat = active;
            if (!chat?.group || !window.confirm('Leave this group?')) return;
            elements['leave-group'].disabled = true;
            try {
                await request(chat.path + '/leave', {});
                if (!signal.aborted && chat === active) open('', true);
            } catch (error) {
                if (!signal.aborted && chat === active) dialogError('members', error.message);
            } finally {
                elements['leave-group'].disabled = false;
            }
        }, {signal});

        root.addEventListener('click', event => {
            const row = event.target.closest('[data-msg-path]');
            const button = event.target.closest('[data-msg-tab]');
            if (button && button.dataset.msgTab !== tab) {
                const next = button.dataset.msgTab;
                if (active && active.archived !== (next === 'archived')) open('', true);
                setTab(next);
                button.focus({preventScroll: true});
            }
            if (!row || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            open(row.dataset.msgPath, true);
        }, {signal});
        elements.search.addEventListener('input', renderList, {signal});
        elements.browse.addEventListener('click', () => {
            setTab('friends');
            tabs.find(button => button.dataset.msgTab === 'friends').focus();
        }, {signal});
        elements.back.addEventListener('click', () => open('', true), {signal});
        elements.scroll.addEventListener('scroll', () => {
            if (atBottom()) {
                elements.jump.hidden = true;
                markRead(active);
            }
        }, {signal, passive: true});
        elements.jump.addEventListener('click', () => {
            scrollToBottom();
            elements.scroll.focus({preventScroll: true});
            markRead(active);
        }, {signal});
        elements.older.addEventListener('click', async () => {
            const chat = active;
            elements.older.disabled = true;
            try {
                const data = await request(chat.path + '?before=' + chat.first);
                if (signal.aborted || chat !== active) return;
                addMessages(chat, data.messages, true);
                elements.older.hidden = !data.more;
            } catch (error) {
                if (!signal.aborted && chat === active) historyState(error.message);
            } finally {
                if (chat === active) elements.older.disabled = false;
            }
        }, {signal});
        elements.input.addEventListener('input', () => {
            drafts.set(active.path, {value: elements.input.value});
            sendError('');
            updateSend();
        }, {signal});
        elements.input.addEventListener('keydown', event => {
            if (event.key === 'Enter' && !event.shiftKey && !event.isComposing && !mobile.matches) {
                event.preventDefault();
                elements.composer.requestSubmit();
            }
        }, {signal});
        elements.composer.addEventListener('submit', async event => {
            event.preventDefault();
            const chat = active;
            const value = elements.input.value;
            const body = value.trim();
            if (!chat?.canSend || sending || Date.now() < retryAt || !body) return;
            if (Array.from(body).length > limit) {
                sendError('Messages must be 1 to 2,000 characters.');
                return;
            }
            const draft = drafts.get(chat.path) || {value};
            draft.key ||= clientKey();
            drafts.set(chat.path, draft);
            sending = true;
            sendError('');
            updateSend();
            try {
                await request(chat.path, {body, key: draft.key});
                if (drafts.get(chat.path) === draft) {
                    drafts.delete(chat.path);
                    if (active?.path === chat.path) elements.input.value = '';
                }
                if (active?.path === chat.path) {
                    active.followNext = true;
                    scrollToBottom();
                }
                sync();
            } catch (error) {
                if (!signal.aborted && error.status === 429 && error.retryAfter > 0) {
                    retryAt = Date.now() + error.retryAfter * 1000;
                    clearTimeout(retryTimer);
                    retryTimer = setTimeout(updateSend, error.retryAfter * 1000 + 10);
                }
                if (!signal.aborted && active?.path === chat.path) {
                    sendError(error.message);
                    if (error.status === 403 || error.status === 404) sync();
                }
            } finally {
                sending = false;
                if (!signal.aborted) updateSend();
            }
        }, {signal});
        document.addEventListener('visibilitychange', () => {
            if (!document.hidden) sync();
        }, {signal});
        document.addEventListener('wempotexia:messages-update', sync, {signal});

        const poll = setInterval(() => {
            if (!document.hidden && (liveNavbar?.socket.readyState !== WebSocket.OPEN || Date.now() - syncedAt > 20000)) sync();
        }, 4000);
        mounted.set(root, () => {
            lifecycle.abort();
            clearInterval(poll);
            clearTimeout(retryTimer);
            mounted.delete(root);
        });
        const initial = root.dataset.peer;
        if (Number(initial) > 0) {
            open(root.dataset.archived === 'true' ? '/archived/' + initial : chatPath(initial, root.dataset.group === 'true'), false);
        } else {
            sync();
        }
    }

    function init() {
        const navbar = document.querySelector('[data-navbar-user]');
        const user = Number(navbar?.dataset.navbarUser) || 0;
        if (user !== (liveNavbar?.user || 0)) {
            stopNavbar();
            if (user) liveNavbar = startNavbar(user);
        }
        if (liveNavbar && liveNavbar.navbar !== navbar) {
            liveNavbar.navbar = navbar;
            liveNavbar.notifications.attach(document.getElementById('siteNotification'));
            renderNavbar(navbar, liveNavbar.counts);
            liveNavbar.refreshCounts();
        }

        const root = document.querySelector('[data-messages]');
        if (root && !mounted.has(root)) mount(root);
    }

    function stop() {
        stopNavbar();
        const root = document.querySelector('[data-messages]');
        if (root) mounted.get(root)?.();
    }

    document.addEventListener('DOMContentLoaded', init);
    document.addEventListener('htmx:load', init);
    document.addEventListener('htmx:historyRestore', init);
    document.addEventListener('htmx:beforeCleanupElement', event => {
        mounted.get(event.target)?.();
    });
    window.addEventListener('pagehide', stop);
    window.addEventListener('pageshow', init);
})();
