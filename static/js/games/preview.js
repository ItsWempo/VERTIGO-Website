(() => {
    const carousel = document.currentScript.closest('.crlpreview');
    const track = carousel.querySelector('.crlcnt');
    const toggle = carousel.querySelector('.crlpreview-toggle');
    const motion = window.matchMedia('(prefers-reduced-motion: reduce)');
    const hover = window.matchMedia('(hover: hover)');
    let paused = false;
    let lastScroll = 0;

    const updateToggle = () => {
        toggle.hidden = carousel.hasAttribute('data-reduced-motion') || motion.matches ||
            track.scrollWidth <= track.clientWidth + 1;
    };

    toggle.addEventListener('click', () => {
        paused = !paused;
        toggle.textContent = paused ? 'Resume carousel' : 'Pause carousel';
    });

    track.addEventListener('scroll', () => {
        lastScroll = performance.now();
    });

    const observer = new ResizeObserver(updateToggle);
    observer.observe(track);
    motion.addEventListener('change', updateToggle);
    updateToggle();

    const timer = window.setInterval(() => {
        if (!carousel.isConnected) {
            window.clearInterval(timer);
            observer.disconnect();
            motion.removeEventListener('change', updateToggle);
            return;
        }

        if (toggle.hidden || paused || document.hidden || track.matches(':focus-within') ||
            (hover.matches && track.matches(':hover')) || performance.now() - lastScroll < 800) {
            return;
        }

        if (track.scrollLeft >= track.scrollWidth - track.clientWidth - 1) {
            track.scrollLeft = 0;
            return;
        }

        const gap = parseFloat(getComputedStyle(track).columnGap);
        track.scrollBy({ left: track.firstElementChild.offsetWidth + gap, behavior: 'smooth' });
    }, 3200);
})();
