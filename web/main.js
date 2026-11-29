(function () {
  'use strict';

  var root = document.documentElement;
  var header = document.getElementById('site-header');
  var themeBtn = document.getElementById('theme-toggle');
  var metaTheme = document.getElementById('meta-theme-color');
  var menuBtn = document.getElementById('mobile-menu-btn');
  var navLinksWrap = document.getElementById('nav-links');
  var heroWindow = document.getElementById('hero-window');
  var workflowWrap = document.getElementById('workflow-wrap');
  var workflowSteps = Array.prototype.slice.call(document.querySelectorAll('.workflow-step'));
  var navItems = Array.prototype.slice.call(document.querySelectorAll('.nav-link[data-nav]'));

  // 1. 明/暗主题切换与持久化
  function applyTheme(theme) {
    root.setAttribute('data-theme', theme);
    if (metaTheme) {
      metaTheme.setAttribute('content', theme === 'dark' ? '#0d1117' : '#f8fafc');
    }
    try {
      localStorage.setItem('catcher-theme', theme);
    } catch (e) {}
  }

  if (themeBtn) {
    themeBtn.addEventListener('click', function () {
      var current = root.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
      applyTheme(current === 'dark' ? 'light' : 'dark');
    });
  }

  // 2. 移动端导航开关
  if (menuBtn && navLinksWrap) {
    menuBtn.addEventListener('click', function () {
      var open = navLinksWrap.classList.toggle('is-open');
      menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    });

    navLinksWrap.addEventListener('click', function (ev) {
      if (ev.target && ev.target.classList && ev.target.classList.contains('nav-link')) {
        navLinksWrap.classList.remove('is-open');
        menuBtn.setAttribute('aria-expanded', 'false');
      }
    });
  }

  // 3. 区块错峰渐入
  var revealEls = Array.prototype.slice.call(document.querySelectorAll('.reveal'));
  if ('IntersectionObserver' in window) {
    var revealObserver = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            entry.target.classList.add('is-visible');
            revealObserver.unobserve(entry.target);
          }
        });
      },
      { threshold: 0.12, rootMargin: '0px 0px -40px 0px' }
    );
    revealEls.forEach(function (el) {
      revealObserver.observe(el);
    });
  } else {
    revealEls.forEach(function (el) {
      el.classList.add('is-visible');
    });
  }

  // 4. ScrollSpy 顶部导航高亮
  var trackedSections = navItems
    .map(function (link) {
      var id = link.getAttribute('data-nav');
      return id ? document.getElementById(id) : null;
    })
    .filter(Boolean);

  function updateNavActive() {
    var offset = 140;
    var activeId = '';
    for (var i = 0; i < trackedSections.length; i++) {
      var sec = trackedSections[i];
      var rect = sec.getBoundingClientRect();
      if (rect.top <= offset && rect.bottom > 100) {
        activeId = sec.id;
      }
    }
    navItems.forEach(function (link) {
      link.classList.toggle('is-active', link.getAttribute('data-nav') === activeId);
    });
  }

  // 5. 从上到下滚动驱动：进度条、环境光演变、首屏窗体归正、三步工作流导轨点亮
  var ticking = false;
  function updateScrollEffects() {
    ticking = false;
    var scrollTop = window.scrollY || window.pageYOffset || 0;
    var maxScroll = Math.max(1, document.documentElement.scrollHeight - window.innerHeight);
    var progress = Math.min(1, Math.max(0, scrollTop / maxScroll));

    root.style.setProperty('--scroll-progress', progress.toFixed(4));

    if (header) {
      header.classList.toggle('is-scrolled', scrollTop > 12);
    }

    // 首屏窗口微透视归正（前 520px 内由 6deg -> 0deg，scale 0.965 -> 1）
    if (heroWindow) {
      var heroProgress = Math.min(1, Math.max(0, scrollTop / 520));
      var tilt = (1 - heroProgress) * 6;
      var scale = 0.965 + heroProgress * 0.035;
      root.style.setProperty('--hero-tilt', tilt.toFixed(2) + 'deg');
      root.style.setProperty('--hero-scale', scale.toFixed(4));
    }

    // 三步工作流纵向导轨填充 & 步骤节点高亮
    if (workflowWrap) {
      var wRect = workflowWrap.getBoundingClientRect();
      var triggerY = window.innerHeight * 0.56;
      var wProgress = Math.min(1, Math.max(0, (triggerY - wRect.top) / Math.max(1, wRect.height)));
      root.style.setProperty('--workflow-progress', wProgress.toFixed(4));

      workflowSteps.forEach(function (step) {
        var sRect = step.getBoundingClientRect();
        var isPassed = sRect.top <= window.innerHeight * 0.62;
        step.classList.toggle('is-step-active', isPassed);
      });
    }

    updateNavActive();
  }

  function onScrollOrResize() {
    if (!ticking) {
      ticking = true;
      window.requestAnimationFrame(updateScrollEffects);
    }
  }

  window.addEventListener('scroll', onScrollOrResize, { passive: true });
  window.addEventListener('resize', onScrollOrResize, { passive: true });
  updateScrollEffects();

  // 6. Bento 卡片鼠标悬停径向光斑跟随
  var bentoCards = Array.prototype.slice.call(document.querySelectorAll('.bento-card'));
  bentoCards.forEach(function (card) {
    card.addEventListener('mousemove', function (ev) {
      var rect = card.getBoundingClientRect();
      card.style.setProperty('--mouse-x', ev.clientX - rect.left + 'px');
      card.style.setProperty('--mouse-y', ev.clientY - rect.top + 'px');
    });
  });
})();
