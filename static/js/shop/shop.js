let currentShopPage = 1;
let currentShopCat = 'all';
let currentShopCurrencies = new Set(['all']);
let shopSearchTimer = null;
let shopRequest = null;
let noMoreShopItems = false;
let activeShopGrid = null;
const shopCompactLayout = window.matchMedia('(max-width: 860px)');

const shopEsc = function(str) {
    if (window.escapeHTML) return window.escapeHTML(String(str));
    return String(str)
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#039;');
};

function syncShopDisclosures() {
    const sidebar = document.querySelector('.shp-sidebar');
    if (!sidebar) return;

    const desktopExpanded = !sidebar.classList.contains('collapsed');
    const filterCard = sidebar.querySelector('.shp-filter-card');
    const filterExpanded = shopCompactLayout.matches
        ? filterCard.classList.contains('shp-filter-open')
        : desktopExpanded;
    sidebar.querySelector('[aria-controls="shpCatBody"]').setAttribute('aria-expanded', shopCompactLayout.matches || desktopExpanded);
    filterCard.querySelector('[aria-controls="shpFltrBody"]').setAttribute('aria-expanded', filterExpanded);
}

window.toggleShopSidebar = function() {
    const sidebar = document.querySelector('.shp-sidebar');
    if (!sidebar) return;

    const isCollapsed = sidebar.classList.toggle('collapsed');

    try {
        localStorage.setItem('shopFilterCollapsed', isCollapsed ? 'true' : 'false');
    } catch (e) {}
    syncShopDisclosures();
};

window.toggleShopFilterSidebar = function() {
    if (!shopCompactLayout.matches) {
        window.toggleShopSidebar();
        return;
    }
    document.querySelector('.shp-filter-card').classList.toggle('shp-filter-open');
    syncShopDisclosures();
};

function updateShopPill(button, active) {
    button.classList.toggle('active', active);
    button.setAttribute('aria-pressed', active);
}

window.switchShopCategoryTab = function(cat, event) {
    const clickedTab = event ? event.currentTarget : null;
    if (!clickedTab || clickedTab.classList.contains('active')) return;

    document.querySelectorAll('.shp-cat-list .shp-cat-item').forEach(tab => updateShopPill(tab, tab === clickedTab));

    currentShopCat = cat;
    window.fetchShopItems(1, false);
};

window.selectShopCurrencyPill = function(currency, btn) {
    if (!btn) return;

    if (currency === 'all') {
        currentShopCurrencies.clear();
    } else {
        currentShopCurrencies.delete('all');
        if (currentShopCurrencies.has(currency)) {
            currentShopCurrencies.delete(currency);
        } else {
            currentShopCurrencies.add(currency);
        }
    }
    if (currentShopCurrencies.size === 0) currentShopCurrencies.add('all');
    document.querySelectorAll('.shp-currency-pills .crttypebtn').forEach(pill => {
        updateShopPill(pill, currentShopCurrencies.has(pill.dataset.currency));
    });

    window.fetchShopItems(1, false);
};

const shopOffRibbonHTML = `<div class="shp-ribbon shp-ribbon-off">
    <img src="/static/useful/icons/off.png" class="shp-ribicon" alt="Offsale">
    <span class="shp-ribtext">OFFSALE</span>
</div>`;

const shopSpecialRibbonHTML = `<div class="shp-ribbon shp-ribbon-special">
    <img src="/static/useful/icons/special.png" class="shp-ribicon" alt="Special">
    <span class="shp-ribtext">SPECIAL</span>
</div>`;

const shop3DaysRibbonHTML = `<div class="shp-ribbon shp-ribbon-3days">
    <img src="/static/useful/icons/limt.png" class="shp-ribicon" alt="Timed">
    <span class="shp-ribtext">3 DAYS</span>
</div>`;

window.shopItemCardHTML = function(item) {
    const safeName = shopEsc(item.name);
    const safeCreator = shopEsc(item.creator_name);
    const safeType = shopEsc(item.type);
    const isSpecial = item.special === 'true';
    const isSoldOut = item.original_stock > 0 && item.stock <= 0;
    const canResell = isSpecial && isSoldOut && item.approval_state === 'approved' && item.offsale !== 'true';
    const isOffsale = !canResell && (item.onsale === 'false' || item.offsale === 'true');
    const isTimer = item.timer === 'true' || item.limited_time === 'true' || Boolean(item.time_left || item.days_left);

    let ribbonHtml = '';
    if (isOffsale) {
        ribbonHtml = shopOffRibbonHTML;
    } else if (isSpecial) {
        ribbonHtml = shopSpecialRibbonHTML;
    } else if (isTimer) {
        const timerText = shopEsc(item.timer_text || (item.days_left ? `${item.days_left} DAYS` : '3 DAYS'));
        ribbonHtml = `<div class="shp-ribbon shp-ribbon-3days">
            <img src="/static/useful/icons/limt.png" class="shp-ribicon" alt="Timed">
            <span class="shp-ribtext">${timerText}</span>
        </div>`;
    }

    let priceHtml = '';
    if (canResell) {
        priceHtml = '<span class="shp-stock-note">Resale</span>';
    } else if (isOffsale) {
        priceHtml = '<span class="shp-price-off">Offsale</span>';
    } else if (isSoldOut) {
        priceHtml = '<span class="shp-price-off">Sold out</span>';
    } else if (item.bucks === 0 && item.bits === 0) {
        priceHtml = '<span class="shp-price-free">Free</span>';
    } else {
        if (item.bucks > 0) {
            priceHtml += `<span class="shp-price-val">
                <img src="/static/useful/icons/verticec.png" class="shp-price-ico" alt="Vertices">
                <span>${item.bucks}</span>
            </span>`;
        }
        if (item.bits > 0) {
            priceHtml += `<span class="shp-price-val">
                <img src="/static/useful/icons/ticketc.png" class="shp-price-ico" alt="Tickets">
                <span>${item.bits}</span>
            </span>`;
        }
    }
    if (isSpecial && !isOffsale && item.stock > 0) {
        priceHtml += `<span class="shp-stock-note">${item.stock} left</span>`;
    }

    return `
        <a class="shp-card" data-id="${item.id}" href="/shop/item/${item.id}">
            <div class="avtitmimg${isOffsale ? ' shp-offimg' : ''}">
                <img src="/api/v1/avatar/shop/${encodeURIComponent(safeType)}/${item.id}" alt="${safeName}" loading="lazy" class="avtldimg" onerror="this.src='/static/useful/temp/pfp.png'; this.classList.add('ld');" onload="this.classList.add('ld');">
            </div>
            ${ribbonHtml}
            <div class="avtitmmeta">
                <span class="avtitmnm">${safeName}</span>
                <span class="avtitmcr">by ${safeCreator}</span>
            </div>
            <div class="shp-price-row">
                ${priceHtml}
            </div>
        </a>
    `;
};

function checkShopViewport(distance) {
    if (shopRequest || noMoreShopItems) return;

    const grid = document.getElementById('shopGrid');
    if (!grid) return;

    const wrap = grid.closest('.shp-wrap');
    const viewportBottom = Math.min(window.innerHeight, wrap.getBoundingClientRect().bottom);

    if (grid.getBoundingClientRect().bottom <= viewportBottom + distance) {
        window.fetchShopItems(currentShopPage + 1, true);
    }
}

const checkShopViewportFill = () => checkShopViewport(150);

window.fetchShopItems = function(page = 1, append = false) {
    if (append && (shopRequest || noMoreShopItems)) return;

    const grid = document.getElementById('shopGrid');
    if (!grid) return;

    shopRequest?.abort();
    const request = new AbortController();
    shopRequest = request;

    const spinnerHtml = '<div id="shopScrollSpinner" class="musld" style="grid-column: 1 / -1;"><svg class="dmspn" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg">' +
        '<rect class="sq sq-1" x="43" y="7" width="14" height="14"/>' +
        '<rect class="sq sq-2" x="25" y="25" width="14" height="14"/>' +
        '<rect class="sq sq-3" x="7" y="43" width="14" height="14"/>' +
        '<rect class="sq sq-4" x="25" y="61" width="14" height="14"/>' +
        '<rect class="sq sq-5" x="43" y="79" width="14" height="14"/>' +
        '<rect class="sq sq-6" x="61" y="61" width="14" height="14"/>' +
        '<rect class="sq sq-7" x="79" y="43" width="14" height="14"/>' +
        '<rect class="sq sq-8" x="61" y="25" width="14" height="14"/>' +
        '</svg></div>';

    if (!append) {
        currentShopPage = 1;
        noMoreShopItems = false;
        grid.innerHTML = spinnerHtml;
    } else {
        const existingSpinner = document.getElementById('shopScrollSpinner');
        if (!existingSpinner) {
            grid.insertAdjacentHTML('beforeend', spinnerHtml);
        }
    }

    const barSearch = document.getElementById('shopBarSearch');
    const sideSearch = document.getElementById('shopSearchInput');
    const q = (sideSearch && sideSearch.value.trim()) || (barSearch && barSearch.value.trim()) || '';

    const sortEl = document.getElementById('shopSortSelect');
    const sort = sortEl ? sortEl.value : 'newest';

    const minPriceEl = document.getElementById('shopMinPrice');
    const minPrice = minPriceEl ? minPriceEl.value.trim() : '0';

    const maxPriceEl = document.getElementById('shopMaxPrice');
    const maxPrice = maxPriceEl ? maxPriceEl.value.trim() : '0';

    const creatorEl = document.getElementById('shopCreatorInput');
    const creator = creatorEl ? creatorEl.value.trim() : '';

    const currencyStr = Array.from(currentShopCurrencies).join(',');

    const params = new URLSearchParams({
        category: currentShopCat,
        q: q,
        currency: currencyStr,
        sort: sort,
        min_price: minPrice,
        max_price: maxPrice,
        creator: creator,
        page: page,
        limit: 20
    });

    fetch('/api/v1/shop/items?' + params.toString(), {signal: request.signal})
        .then(res => res.json())
        .then(data => {
            if (request.signal.aborted || !grid.isConnected) return;
            grid.querySelector('#shopScrollSpinner')?.remove();

            if (!data || data.error) {
                if (!append) {
                    grid.innerHTML = '<div class="feedemt" style="grid-column: 1 / -1;">Failed to load shop items.</div>';
                }
                return;
            }

            const totalPages = Math.max(1, data.total_pages || 1);

            if (!data.items || data.items.length === 0) {
                if (!append) {
                    grid.innerHTML = '<div class="feedemt" style="grid-column: 1 / -1;">No items found matching your filters.</div>';
                }
                noMoreShopItems = true;
            } else {
                const cardsHtml = data.items.map(item => window.shopItemCardHTML(item)).join('');
                if (!append) {
                    grid.innerHTML = cardsHtml;
                } else {
                    grid.insertAdjacentHTML('beforeend', cardsHtml);
                }

                grid.querySelectorAll('.avtldimg').forEach(img => {
                    if (img.complete) {
                        img.classList.add('ld');
                    }
                });

                currentShopPage = page;
                if (page >= totalPages) {
                    noMoreShopItems = true;
                }
            }

            grid.dataset.page = currentShopPage;
            grid.dataset.totalPages = noMoreShopItems ? currentShopPage : totalPages;
            setTimeout(checkShopViewportFill, 100);

            try {
                const url = new URL(window.location.href);
                if (q) url.searchParams.set('q', q); else url.searchParams.delete('q');
                if (currentShopCat !== 'all') url.searchParams.set('cat', currentShopCat); else url.searchParams.delete('cat');
                if (currencyStr && currencyStr !== 'all') url.searchParams.set('currency', currencyStr); else url.searchParams.delete('currency');
                if (sort !== 'newest') url.searchParams.set('sort', sort); else url.searchParams.delete('sort');
                if (page > 1) url.searchParams.set('page', page); else url.searchParams.delete('page');
                window.history.replaceState({}, document.title, url.search ? url.pathname + url.search : url.pathname);
            } catch (e) {}
        })
        .catch(() => {
            if (request.signal.aborted || !grid.isConnected) return;
            grid.querySelector('#shopScrollSpinner')?.remove();
            if (!append) {
                grid.innerHTML = '<div class="feedemt" style="grid-column: 1 / -1;">Error loading shop items.</div>';
            }
        })
        .finally(() => {
            if (shopRequest === request) shopRequest = null;
        });
};

function handleShopScroll(event) {
    if (event.target === document || event.target === activeShopGrid?.closest('.shp-wrap')) {
        checkShopViewport(350);
    }
}

window.resetShopFilters = function() {
    const barSearch = document.getElementById('shopBarSearch');
    const sideSearch = document.getElementById('shopSearchInput');
    if (barSearch) barSearch.value = '';
    if (sideSearch) sideSearch.value = '';

    currentShopCurrencies.clear();
    currentShopCurrencies.add('all');
    document.querySelectorAll('.shp-currency-pills .crttypebtn').forEach(p => {
        updateShopPill(p, p.dataset.currency === 'all');
    });

    const sortInput = document.getElementById('shopSortSelect');
    if (sortInput) sortInput.value = 'newest';

    const minPriceEl = document.getElementById('shopMinPrice');
    if (minPriceEl) minPriceEl.value = '';

    const maxPriceEl = document.getElementById('shopMaxPrice');
    if (maxPriceEl) maxPriceEl.value = '';

    const creatorEl = document.getElementById('shopCreatorInput');
    if (creatorEl) creatorEl.value = '';

    document.querySelectorAll('.shp-cat-list .shp-cat-item').forEach(tab => {
        updateShopPill(tab, tab.dataset.cat === 'all');
    });
    document.querySelector('.shp-cat-list').scrollLeft = 0;
    currentShopCat = 'all';

    window.fetchShopItems(1, false);
};

const initShopPage = () => {
    const grid = document.getElementById('shopGrid');
    if (grid === activeShopGrid) return;

    clearTimeout(shopSearchTimer);
    shopRequest?.abort();
    shopRequest = null;
    activeShopGrid = grid;
    if (!grid) return;

    currentShopPage = Number(grid.dataset.page) || 1;
    noMoreShopItems = currentShopPage >= Number(grid.dataset.totalPages || 1);

    const activeTab = document.querySelector('.shp-cat-list .shp-cat-item.active');
    currentShopCat = activeTab?.dataset.cat || 'all';
    document.querySelectorAll('.shp-cat-list .shp-cat-item').forEach(tab => updateShopPill(tab, tab === activeTab));
    if (shopCompactLayout.matches && activeTab) {
        const list = activeTab.closest('.shp-cat-list');
        if (activeTab.getBoundingClientRect().right > list.getBoundingClientRect().right) {
            list.scrollLeft += activeTab.getBoundingClientRect().left - list.getBoundingClientRect().left;
        }
    }

    currentShopCurrencies.clear();
    const activePills = document.querySelectorAll('.shp-currency-pills .crttypebtn.active');
    if (activePills.length > 0) {
        activePills.forEach(p => {
            if (p.dataset.currency) currentShopCurrencies.add(p.dataset.currency);
        });
    } else {
        currentShopCurrencies.add('all');
    }

    document.querySelectorAll('.shp-currency-pills .crttypebtn').forEach(pill => {
        updateShopPill(pill, currentShopCurrencies.has(pill.dataset.currency));
    });

    try {
        document.querySelector('.shp-sidebar').classList.toggle('collapsed', localStorage.getItem('shopFilterCollapsed') === 'true');
    } catch (e) {}
    syncShopDisclosures();

    const barSearch = document.getElementById('shopBarSearch');
    const sideSearch = document.getElementById('shopSearchInput');

    const handleSearchInput = function(event) {
        const otherSearch = event.target === barSearch ? sideSearch : barSearch;
        if (otherSearch) otherSearch.value = event.target.value;
        if (shopSearchTimer) clearTimeout(shopSearchTimer);
        shopSearchTimer = setTimeout(() => window.fetchShopItems(1, false), 300);
    };

    if (barSearch) barSearch.oninput = handleSearchInput;
    if (sideSearch) sideSearch.oninput = handleSearchInput;

    grid.querySelectorAll('.avtldimg').forEach(img => {
        if (img.complete) img.classList.add('ld');
    });
};

if (!window.__shopCardNavBound) {
    window.__shopCardNavBound = true;
    document.addEventListener('click', function(event) {
        var card = event.target.closest('#shopGrid a.shp-card');
        if (card && !card.hasAttribute('hx-get') && window.navigateWithHistory &&
            !event.defaultPrevented && event.button === 0 && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) {
            event.preventDefault();
            window.navigateWithHistory(card.href);
        }
    });
}

initShopPage();

document.addEventListener('htmx:afterSettle', initShopPage);
document.addEventListener('htmx:historyRestore', initShopPage);
document.addEventListener('scroll', handleShopScroll, {capture: true, passive: true});
window.addEventListener('resize', checkShopViewportFill);
shopCompactLayout.addEventListener('change', syncShopDisclosures);
