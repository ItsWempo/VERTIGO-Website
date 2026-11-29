(() => {
    for (const form of document.querySelectorAll('[data-exchange-form]')) {
        const amount = form.elements.amount;
        const preview = form.querySelector('.currency-preview');
        const output = preview.querySelector('output');
        const receive = Number(form.dataset.receive);
        const spend = Number(amount.step);

        function updatePreview() {
            amount.setCustomValidity(amount.value && !/^\d+$/.test(amount.value) ? 'Enter a whole amount.' : '');
            output.value = amount.validity.valid
                ? (amount.valueAsNumber / spend * receive).toLocaleString()
                : '—';
        }

        amount.addEventListener('input', updatePreview);
        updatePreview();
        preview.hidden = false;
    }
})();
