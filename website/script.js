(function () {
  'use strict';

  /* Scroll reveal */
  var reveals = document.querySelectorAll('.reveal');
  if ('IntersectionObserver' in window) {
    var observer = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) {
          entry.target.classList.add('is-visible');
          observer.unobserve(entry.target);
        }
      });
    }, { threshold: 0.08, rootMargin: '0px 0px -30px 0px' });
    reveals.forEach(function (el) { observer.observe(el); });
  } else {
    reveals.forEach(function (el) { el.classList.add('is-visible'); });
  }

  /* Nav */
  var nav = document.querySelector('.nav');
  var toggle = document.getElementById('navToggle');
  var links = document.getElementById('navLinks');

  function onScrollNav() { nav.classList.toggle('scrolled', window.scrollY > 20); }
  window.addEventListener('scroll', onScrollNav, { passive: true });
  onScrollNav();

  function closeMenu() {
    links.classList.remove('open');
    toggle.setAttribute('aria-expanded', 'false');
    toggle.setAttribute('aria-label', '打开菜单');
  }
  toggle.addEventListener('click', function () {
    var open = links.classList.toggle('open');
    toggle.setAttribute('aria-expanded', String(open));
    toggle.setAttribute('aria-label', open ? '关闭菜单' : '打开菜单');
  });
  links.addEventListener('click', function (e) { if (e.target.closest('a')) closeMenu(); });
  document.addEventListener('click', function (e) {
    if (!e.target.closest('.nav') && links.classList.contains('open')) closeMenu();
  });

  /* Hero parallax */
  var stage = document.getElementById('heroStage');
  if (stage && window.matchMedia('(pointer: fine)').matches) {
    stage.addEventListener('mousemove', function (e) {
      var r = stage.getBoundingClientRect();
      var mx = ((e.clientX - r.left) / r.width - 0.5) * 2;
      var my = ((e.clientY - r.top) / r.height - 0.5) * 2;
      stage.style.setProperty('--mx', mx.toFixed(3));
      stage.style.setProperty('--my', my.toFixed(3));
    });
    stage.addEventListener('mouseleave', function () {
      stage.style.setProperty('--mx', 0);
      stage.style.setProperty('--my', 0);
    });
  }

  /* Scroll-synced storytelling */
  var story = document.getElementById('story');
  var steps = Array.prototype.slice.call(document.querySelectorAll('.story-step'));
  var frames = Array.prototype.slice.call(document.querySelectorAll('.story-frame'));
  var bar = document.getElementById('storyBar');
  var count = document.getElementById('storyCount');
  var active = 0;
  var ticking = false;

  function pad(n) { return n < 10 ? '0' + n : String(n); }

  function updateStory() {
    ticking = false;
    if (!story || !steps.length) return;
    var rect = story.getBoundingClientRect();
    var range = story.offsetHeight - window.innerHeight;
    var p = range > 0 ? Math.min(1, Math.max(0, -rect.top / range)) : 0;
    var idx = Math.min(steps.length - 1, Math.floor(p * steps.length + 0.0001));
    if (Date.now() < stepLockUntil && idx !== active) {
      bar.style.width = (p * 100).toFixed(2) + '%';
      count.textContent = pad(active + 1) + ' / ' + pad(steps.length);
      return;
    }
    if (idx !== active) {
      steps[active].classList.remove('is-active');
      frames[active].classList.remove('is-active');
      active = idx;
      steps[active].classList.add('is-active');
      frames[active].classList.add('is-active');
    }
    bar.style.width = (p * 100).toFixed(2) + '%';
    count.textContent = pad(active + 1) + ' / ' + pad(steps.length);
  }

  function requestStoryUpdate() {
    if (!ticking) {
      ticking = true;
      window.requestAnimationFrame(updateStory);
    }
  }
  window.addEventListener('scroll', requestStoryUpdate, { passive: true });
  window.addEventListener('resize', requestStoryUpdate);
  updateStory();

  /* Keep one wheel gesture to one step */
  var stepLockUntil = 0;
  var gestureUntil = 0;
  function goStep(dir) {
    var rect = story.getBoundingClientRect();
    var range = story.offsetHeight - window.innerHeight;
    var stepSize = range / steps.length;
    var idx = Math.min(steps.length - 1, Math.max(0,
      Math.floor(Math.min(1, Math.max(0, -rect.top / range)) * steps.length + 0.0001) + dir));
    if (idx === active) return false;
    stepLockUntil = Date.now() + 700;
    steps[active].classList.remove('is-active');
    frames[active].classList.remove('is-active');
    active = idx;
    steps[active].classList.add('is-active');
    frames[active].classList.add('is-active');
    count.textContent = pad(active + 1) + ' / ' + pad(steps.length);
    window.scrollTo({ top: window.scrollY + rect.top + stepSize * idx, behavior: 'smooth' });
    return true;
  }
  window.addEventListener('wheel', function (e) {
    if (!story || !steps.length || Math.abs(e.deltaY) < 2) return;
    if (!document.getElementById('lightbox').hidden) return;
    var rect = story.getBoundingClientRect();
    if (rect.bottom < window.innerHeight - 1) return;
    var down = e.deltaY > 0;
    if (rect.top > 1) {
      if (!down || e.deltaY < rect.top) return;
      e.preventDefault();
      window.scrollTo({ top: window.scrollY + rect.top, behavior: 'smooth' });
      return;
    }
    if ((down && active === steps.length - 1) || (!down && active === 0)) return;
    e.preventDefault();
    var now = Date.now();
    gestureUntil = now + 180;
    if (now < stepLockUntil) return;
    if (goStep(down ? 1 : -1)) stepLockUntil = now + 700;
  }, { passive: false, capture: true });

  /* Hero scroll float */
  var hero = document.querySelector('.hero');
  function updateHeroFloat() {
    if (!hero || !stage) return;
    var rect = hero.getBoundingClientRect();
    var p = Math.min(1, Math.max(0, -rect.top / Math.max(rect.height, 1)));
    stage.style.setProperty('--scroll', p.toFixed(3));
  }
  window.addEventListener('scroll', updateHeroFloat, { passive: true });
  updateHeroFloat();

  /* Lightbox */
  var lightbox = document.getElementById('lightbox');
  var lightboxImg = document.getElementById('lightboxImg');
  var lastFocused = null;

  function openLightbox(img) {
    lastFocused = document.activeElement;
    lightboxImg.src = img.currentSrc || img.src;
    lightboxImg.alt = img.alt;
    lightbox.hidden = false;
    document.body.style.overflow = 'hidden';
    lightbox.querySelector('.lightbox-close').focus();
  }
  function closeLightbox() {
    lightbox.hidden = true;
    lightboxImg.src = '';
    document.body.style.overflow = '';
    if (lastFocused) lastFocused.focus();
  }
  document.querySelectorAll('[data-zoom], .stack-card img').forEach(function (img) {
    img.addEventListener('click', function () { openLightbox(img); });
  });
  lightbox.addEventListener('click', function (e) {
    if (e.target === lightbox || e.target.classList.contains('lightbox-close')) closeLightbox();
  });
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
      if (!lightbox.hidden) closeLightbox();
      else if (links.classList.contains('open')) closeMenu();
    }
  });

  /* Download buttons: replace href with real installer URLs when available */
  var toast;
  function showToast(text) {
    if (!toast) {
      toast = document.createElement('div');
      toast.className = 'site-toast';
      document.body.appendChild(toast);
    }
    toast.textContent = text;
    toast.classList.add('show');
    clearTimeout(toast._timer);
    toast._timer = setTimeout(function () { toast.classList.remove('show'); }, 2600);
  }
  document.querySelectorAll('[data-platform]').forEach(function (link) {
    link.addEventListener('click', function (e) {
      e.preventDefault();
      showToast(link.dataset.platform + ' 安装包地址待配置');
    });
  });
})();
