(function() {
const initAssetsPage = () => {
    document.querySelectorAll('#assetGrid img.avtldimg, #itemGrid img.avtldimg').forEach(img => {
        if (img.complete && img.naturalWidth > 0) {
            img.classList.add('ld');
        } else {
            img.onload = () => img.classList.add('ld');
        }
    });

    [['assetSearch', 'assetGrid'], ['itemSearch', 'itemGrid']].forEach(function(pair) {
        const searchInput = document.getElementById(pair[0]);
        if (!searchInput) return;
        searchInput.oninput = function() {
            const q = this.value.trim().toLowerCase();
            document.querySelectorAll('#' + pair[1] + ' .shp-card, #' + pair[1] + ' .avtitm').forEach(item => {
                const nameEl = item.querySelector('.avtitmnm');
                const match = !q || (nameEl && nameEl.textContent.toLowerCase().indexOf(q) !== -1);
                item.style.setProperty('display', match ? '' : 'none', match ? '' : 'important');
            });
        };
    });
};

initAssetsPage();
if (!window.__assetsPageWired) {
    window.__assetsPageWired = true;
    document.addEventListener('htmx:afterSettle', initAssetsPage);
}

})();
