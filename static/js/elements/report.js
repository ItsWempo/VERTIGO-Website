(function() {
    const triggers = new WeakMap();

    window.createContentScrubLink = function(kind, id) {
        const template = document.getElementById('contentScrubLink');
        if (!template) return null;
        const link = template.content.firstElementChild.cloneNode(true);
        link.href = '/admin/content/' + kind + '/' + id;
        return link;
    };

    window.createReportFlag = function(kind, id) {
        const template = document.getElementById('reportFlag');
        if (!template) return null;
        const flag = template.content.firstElementChild.cloneNode(true);
        flag.dataset.report = kind + '/' + id;
        return flag;
    };

    document.addEventListener('click', function(event) {
        const dialog = document.getElementById('reportDialog');
        if (!dialog) return;
        if (event.target.closest('[data-report-close]')?.closest('dialog') === dialog) {
            if (!dialog.querySelector('[type="submit"]').disabled) dialog.close();
            return;
        }
        const flag = event.target.closest('[data-report]');
        if (!flag || dialog.open) return;
        const [kind, id] = flag.dataset.report.split('/');
        const form = dialog.querySelector('form');
        form.reset();
        form.elements.target_type.value = kind;
        form.elements.target_id.value = id;
        form.querySelector('[role="alert"]').hidden = true;
        form.hidden = false;
        dialog.querySelector('.report-confirmation').hidden = true;
        triggers.set(dialog, flag);
        flag.focus({preventScroll: true});
        dialog.showModal();
    });

    document.addEventListener('close', function(event) {
        const dialog = event.target;
        if (dialog.open) return;
        const flag = triggers.get(dialog);
        if (!flag) return;
        triggers.delete(dialog);
        const current = flag.isConnected ? flag : document.querySelector(`[data-report="${CSS.escape(flag.dataset.report)}"]`);
        current?.focus({preventScroll: true});
    }, true);

    document.addEventListener('cancel', function(event) {
        if (event.target.id === 'reportDialog' && event.target.querySelector('[type="submit"]').disabled) {
            event.preventDefault();
        }
    }, true);

    document.addEventListener('submit', async function(event) {
        const form = event.target;
        const dialog = form.closest('#reportDialog');
        if (!dialog) return;
        event.preventDefault();
        const submit = form.querySelector('[type="submit"]');
        if (submit.disabled) return;
        const status = form.querySelector('[role="alert"]');
        status.hidden = true;
        submit.disabled = true;
        try {
            const response = await fetch(form.action, {
                method: 'POST',
                body: new URLSearchParams(new FormData(form)),
                headers: {Accept: 'application/json'},
                redirect: 'error'
            });
            if (response.status !== 204) {
                const result = await response.json();
                throw new Error(result.error || 'Could not send the report. Try again.');
            }
            if (!dialog.open) return;
            form.hidden = true;
            const confirmation = dialog.querySelector('.report-confirmation');
            confirmation.hidden = false;
            confirmation.querySelector('[role="status"]').textContent = 'Report sent.';
            confirmation.querySelector('button').focus();
        } catch (error) {
            status.textContent = error instanceof TypeError || error instanceof SyntaxError
                ? 'Could not send the report. Try again.'
                : error.message;
            status.hidden = false;
        } finally {
            submit.disabled = false;
        }
    });
})();
