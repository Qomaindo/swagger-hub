/**
 * Tailwind v3 config for the standalone CLI.
 *
 * Colour, font-size and spacing tokens come from the template's design system
 * (template/api_precision_engine/DESIGN.md) so template markup can be reused as is.
 * Changes from the template, per the approved design:
 *   - Border radii follow DESIGN.md (the template's generated config had them shifted).
 *   - Method colours: GET emerald, POST indigo, PUT/PATCH violet, DELETE rose. No amber/yellow.
 *   - Aurora accent colours (cyan to indigo to violet) for strips, active nav and focus rings.
 */
module.exports = {
  // Paths are relative to this file, not the working directory.
  content: {
    relative: true,
    files: ['../templates/**/*.html', '../static/js/**/*.js'],
  },
  // Classes built dynamically in JS (e.g. 'm-' + method) must be kept.
  safelist: [
    { pattern: /^m-(get|post|put|patch|delete|head|options|other)$/ },
    { pattern: /^toast-(success|error|info)$/ },
  ],
  theme: {
    extend: {
      fontFamily: {
        sans: ['Inter', 'ui-sans-serif', 'system-ui', '-apple-system', 'Segoe UI', 'sans-serif'],
        mono: ['"JetBrains Mono"', 'ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace'],
        'headline-xl': ['Inter'],
        'headline-xl-mobile': ['Inter'],
        'headline-lg': ['Inter'],
        'headline-md': ['Inter'],
        'headline-sm': ['Inter'],
        'body-lg': ['Inter'],
        'body-md': ['Inter'],
        'body-sm': ['Inter'],
        'label-md': ['Inter'],
        'label-sm': ['Inter'],
        'code-lg': ['"JetBrains Mono"'],
        'code-md': ['"JetBrains Mono"'],
        'code-sm': ['"JetBrains Mono"'],
      },
      fontSize: {
        'headline-xl': ['30px', { lineHeight: '38px', fontWeight: '600' }],
        'headline-xl-mobile': ['24px', { lineHeight: '32px', fontWeight: '600' }],
        'headline-lg': ['22px', { lineHeight: '28px', fontWeight: '600' }],
        'headline-md': ['18px', { lineHeight: '24px', fontWeight: '600' }],
        'headline-sm': ['15px', { lineHeight: '20px', fontWeight: '600' }],
        'body-lg': ['15px', { lineHeight: '22px', fontWeight: '400' }],
        'body-md': ['13px', { lineHeight: '18px', fontWeight: '400' }],
        'body-sm': ['12px', { lineHeight: '16px', fontWeight: '400' }],
        'label-md': ['12px', { lineHeight: '16px', fontWeight: '500' }],
        'label-sm': ['11px', { lineHeight: '14px', fontWeight: '500' }],
        'code-lg': ['14px', { lineHeight: '20px', fontWeight: '400' }],
        'code-md': ['12px', { lineHeight: '18px', fontWeight: '400' }],
        'code-sm': ['11px', { lineHeight: '14px', fontWeight: '500' }],
      },
      colors: {
        // Core foundation (DESIGN.md "Colors")
        canvas: '#FAFAFA',
        ink: '#0F172A',
        line: '#E2E8F0',
        'line-soft': '#F1F5F9',
        accent: '#2563EB',

        // Aurora accents
        aurora: {
          cyan: '#22D3EE',
          indigo: '#6366F1',
          violet: '#8B5CF6',
        },

        // HTTP method base colours (badges use the Tailwind 50/200/600 shades via .m-* classes)
        method: {
          get: '#10B981',
          post: '#6366F1',
          put: '#8B5CF6',
          patch: '#8B5CF6',
          delete: '#F43F5E',
          other: '#64748B',
        },

        // Template tokens, kept so copied template markup renders the same.
        surface: '#f8f9ff',
        'surface-dim': '#cbdbf5',
        'surface-bright': '#f8f9ff',
        'surface-container-lowest': '#ffffff',
        'surface-container-low': '#eff4ff',
        'surface-container': '#e5eeff',
        'surface-container-high': '#dce9ff',
        'surface-container-highest': '#d3e4fe',
        'surface-variant': '#d3e4fe',
        'surface-tint': '#565e74',
        'on-surface': '#0b1c30',
        'on-surface-variant': '#45464d',
        'inverse-surface': '#213145',
        'inverse-on-surface': '#eaf1ff',
        outline: '#76777d',
        'outline-variant': '#c6c6cd',
        primary: '#000000',
        'on-primary': '#ffffff',
        'primary-container': '#131b2e',
        'on-primary-container': '#7c839b',
        'inverse-primary': '#bec6e0',
        'primary-fixed': '#dae2fd',
        'primary-fixed-dim': '#bec6e0',
        'on-primary-fixed': '#131b2e',
        'on-primary-fixed-variant': '#3f465c',
        secondary: '#0051d5',
        'on-secondary': '#ffffff',
        'secondary-container': '#316bf3',
        'on-secondary-container': '#fefcff',
        'secondary-fixed': '#dbe1ff',
        'secondary-fixed-dim': '#b4c5ff',
        'on-secondary-fixed': '#00174b',
        'on-secondary-fixed-variant': '#003ea8',
        tertiary: '#000000',
        'on-tertiary': '#ffffff',
        'tertiary-container': '#002114',
        'on-tertiary-container': '#069669',
        'tertiary-fixed': '#85f8c4',
        'tertiary-fixed-dim': '#68dba9',
        'on-tertiary-fixed': '#002114',
        'on-tertiary-fixed-variant': '#005137',
        error: '#ba1a1a',
        'on-error': '#ffffff',
        'error-container': '#ffdad6',
        'on-error-container': '#93000a',
        background: '#f8f9ff',
        'on-background': '#0b1c30',
      },
      borderRadius: {
        sm: '0.125rem',
        DEFAULT: '0.25rem',
        md: '0.375rem',
        lg: '0.5rem',
        xl: '0.75rem',
        full: '9999px',
      },
      spacing: {
        gutter: '1rem',
        'gutter-desktop': '1.5rem',
        margin: '1rem',
        'margin-desktop': '2rem',
        'space-xs': '0.25rem',
        'space-sm': '0.5rem',
        'space-md': '0.75rem',
        'space-lg': '1.25rem',
        'space-xl': '2rem',
        sidebar: '260px',
      },
      boxShadow: {
        subtle: '0 1px 2px 0 rgba(0, 0, 0, 0.05)',
        hover: '0 2px 4px 0 rgba(0, 0, 0, 0.06), 0 1px 2px 0 rgba(0, 0, 0, 0.04)',
        overlay: '0 4px 12px 0 rgba(0, 0, 0, 0.08), 0 1px 3px 0 rgba(0, 0, 0, 0.05)',
        modal: '0 12px 32px -4px rgba(15, 23, 42, 0.12), 0 4px 8px -2px rgba(15, 23, 42, 0.04)',
      },
      backgroundImage: {
        'aurora-line': 'linear-gradient(90deg, #22D3EE 0%, #6366F1 50%, #8B5CF6 100%)',
      },
      keyframes: {
        'fade-in': { from: { opacity: '0' }, to: { opacity: '1' } },
        'slide-up': {
          from: { opacity: '0', transform: 'translateY(6px)' },
          to: { opacity: '1', transform: 'translateY(0)' },
        },
      },
      animation: {
        'fade-in': 'fade-in 150ms ease-out',
        'slide-up': 'slide-up 180ms ease-out',
      },
    },
  },
  plugins: [],
};
