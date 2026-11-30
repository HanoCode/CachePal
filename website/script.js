/* ==========================================
   CachePal Website - Premium Interactions
   ========================================== */

document.addEventListener('DOMContentLoaded', () => {
  // Mobile navigation toggle
  const html = document.documentElement;
  const navbar = document.querySelector('.navbar');
  const navLinks = document.querySelector('.nav-links');
  const hamburger = document.createElement('button');
  hamburger.className = 'hamburger';
  hamburger.setAttribute('aria-label', '打开导航菜单');
  hamburger.innerHTML = '<span></span>';

  // Insert hamburger in navbar
  const logo = document.querySelector('.logo');
  logo.parentNode.insertBefore(hamburger, logo.nextSibling);

  // Toggle mobile menu
  hamburger.addEventListener('click', () => {
    navLinks.classList.toggle('active');
    html.classList.toggle('nav-open');
    hamburger.classList.toggle('active');
    hamburger.setAttribute('aria-expanded', navLinks.classList.contains('active'));
  });

  // Close menu on link click
  document.querySelectorAll('.nav-links a').forEach(link => {
    link.addEventListener('click', () => {
      navLinks.classList.remove('active');
      html.classList.remove('nav-open');
      hamburger.classList.remove('active');
    });
  });

  // Navbar background on scroll
  let lastScroll = 0;
  window.addEventListener('scroll', () => {
    const currentScroll = window.pageYOffset;

    if (currentScroll > lastScroll && currentScroll > 100) {
      navbar.classList.add('dark');
    } else {
      navbar.classList.remove('dark');
    }

    lastScroll = currentScroll;
  }, { passive: true });

  // Smooth scroll for anchor links
  document.querySelectorAll('a[href^="#"]').forEach(anchor => {
    anchor.addEventListener('click', function (e) {
      const href = this.getAttribute('href');
      if (href === '#') return;

      e.preventDefault();
      const target = document.querySelector(href);
      if (target) {
        const headerOffset = 80;
        const elementPosition = target.getBoundingClientRect().top;
        const offsetPosition = elementPosition + window.pageYOffset - headerOffset;

        window.scrollTo({
          top: offsetPosition,
          behavior: 'smooth'
        });
      }
    });
  });

  // Intersection Observer for fade-in animations
  const observerOptions = {
    threshold: 0.1,
    rootMargin: '0px 0px -50px 0px'
  };

  const observer = new IntersectionObserver((entries) => {
    entries.forEach(entry => {
      if (entry.isIntersecting) {
        entry.target.style.opacity = '1';
        entry.target.style.transform = 'translateY(0)';
      }
    });
  }, observerOptions);

  // Observe all animate elements
  document.querySelectorAll('.fade-in').forEach(el => {
    el.style.opacity = '0';
    el.style.transform = 'translateY(20px)';
    el.style.transition = 'opacity 0.6s ease, transform 0.6s ease';
    observer.observe(el);
  });

  // Parallax effect for hero visual on mouse move
  const heroVisual = document.querySelector('.hero-visual');
  if (heroVisual) {
    document.addEventListener('mousemove', (e) => {
      const mouseX = e.clientX / window.innerWidth - 0.5;
      const mouseY = e.clientY / window.innerHeight - 0.5;

      const heroRect = heroVisual.parentElement.getBoundingClientRect();
      const heroCenterX = heroRect.left + heroRect.width / 2;
      const heroCenterY = heroRect.top + heroRect.height / 2;

      const rotateX = mouseY * 8;
      const rotateY = -mouseX * 8;

      heroVisual.style.transform = `translate(-50%, -50%) perspective(600px) rotateX(${rotateX}deg) rotateY(${rotateY}deg)`;
    });
  }

  // Download button ripple effect
  const downloadBtns = document.querySelectorAll('.download-btn');
  downloadBtns.forEach(btn => {
    btn.addEventListener('click', function(e) {
      e.preventDefault();
      // Create ripple effect
      const ripple = document.createElement('span');
      ripple.className = 'ripple';
      this.appendChild(ripple);

      const rect = this.getBoundingClientRect();
      ripple.style.width = ripple.style.height = Math.max(rect.width, rect.height) + 'px';
      ripple.style.left = (e.clientX - rect.left - ripple.width / 2) + 'px';
      ripple.style.top = (e.clientY - rect.top - ripple.height / 2) + 'px';

      ripple.addEventListener('animationend', () => {
        ripple.remove();
      });
    });
  });

  // Theme toggle based on system preference
  const prefersDark = window.matchMedia('(prefers-color-scheme: dark)');
  if (prefersDark.matches) {
    html.classList.add('dark-mode');
  }

  prefersDark.addEventListener('change', e => {
    if (e.matches) {
      html.classList.add('dark-mode');
    } else {
      html.classList.remove('dark-mode');
    }
  });

  // Scroll progress indicator
  const createProgressBar = () => {
    const progress = document.createElement('div');
    progress.className = 'scroll-progress';
    progress.style.cssText = `
      position: fixed;
      top: 0;
      left: 0;
      height: 3px;
      background: linear-gradient(90deg, var(--accent-primary), var(--accent-secondary));
      z-index: 9999;
      width: 0%;
      transition: width 0.1s linear;
    `;
    document.body.insertBefore(progress, document.body.firstChild);

    let scrollTotal = 0;
    let scrollTotal2 = 0;

    document.addEventListener('scroll', () => {
      const scrollTop = window.pageYOffset;
      const docHeight = document.body.scrollHeight - window.innerHeight;
      const scrollPercent = Math.min(scrollTop / docHeight, 1) * 100;
      progress.style.width = scrollPercent + '%';
    });
  };

  // Initialize scroll progress after a small delay
  setTimeout(createProgressBar, 100);

  // Scroll reveal with staggered delay
  const revealElements = () => {
    const reveals = document.querySelectorAll('.feature-card, .risk-card, .download-card');

    reveals.forEach((el, index) => {
      const rect = el.getBoundingClientRect();
      const isVisible = (
        rect.top < (window.innerHeight || document.documentElement.clientHeight) &&
        rect.bottom >= 0
      );

      if (isVisible) {
        el.style.opacity = '1';
        el.style.transform = 'translateY(0)';
      }
    });
  };

  // Run on load and scroll
  window.addEventListener('load', revealElements);
  window.addEventListener('scroll', revealElements);

  // Card hover ripple effect
  const featureCards = document.querySelectorAll('.feature-card');
  featureCards.forEach(card => {
    card.addEventListener('mousemove', (e) => {
      const rect = card.getBoundingClientRect();
      const x = e.clientX - rect.left;
      const y = e.clientY - rect.top;

      card.style.background = `radial-gradient(circle at ${x}px ${y}px, transparent 10%, var(--card) 10%)`;
    });

    card.addEventListener('mouseleave', () => {
      card.style.background = '';
    });
  });

  // Smooth reveal on scroll
  const io = new IntersectionObserver((entries) => {
    entries.forEach(entry => {
      if (entry.isIntersecting) {
        entry.target.style.opacity = '1';
        entry.target.style.transform = 'translateY(0)';
      }
    });
  }, {
    threshold: 0.1,
    rootMargin: '0px 0px -20px 0px'
  });

  document.querySelectorAll('.feature-card, .risk-card, .download-card').forEach(el => {
    el.style.opacity = '0';
    el.style.transform = 'translateY(20px)';
    el.style.transition = 'opacity 0.5s ease, transform 0.5s ease';
    io.observe(el);
  });
});