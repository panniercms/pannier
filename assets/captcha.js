/* Pannier's captcha script for pannier::form (ADR 0034, phase 3).
 *
 * Each form that asks for a captcha has an element with
 * data-pannier-captcha="<provider>" and data-sitekey. This script loads the
 * provider's own script once per page, only when such an element is on it,
 * and draws the widget in each one, so a form shown twice on a page has
 * two widgets. When the provider's script cannot load, or the widget
 * reports an error, the form says so in its status line, in the visitor's
 * language (data-unavailable), instead of leaving an empty space. The
 * form still posts without a token: the server answers with a clear error.
 *
 * It sets no cookie, sends nothing of its own anywhere, and needs no
 * inline script, so a site's Content Security Policy allows it with
 * 'self' and the provider's sources (docs/forms.md).
 */
(function () {
    'use strict';
    var w = window;
    if (w.pannierCaptcha) {
        w.pannierCaptcha.scan();
        return;
    }

    var providers = {
        turnstile: {
            src: function (o) {
                return 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit&onload=pannierCaptchaReady';
            },
            api: function () {
                return w.turnstile;
            },
            render: function (api, el, o) {
                api.render(el, {
                    sitekey: o.key,
                    language: o.lang || 'auto',
                    'response-field-name': o.field,
                    callback: o.done,
                    'error-callback': o.fail,
                });
            },
        },
        hcaptcha: {
            src: function (o) {
                return (
                    'https://js.hcaptcha.com/1/api.js?render=explicit&recaptchacompat=off&onload=pannierCaptchaReady' +
                    (o.lang ? '&hl=' + encodeURIComponent(o.lang) : '')
                );
            },
            api: function () {
                return w.hcaptcha;
            },
            render: function (api, el, o) {
                api.render(el, { sitekey: o.key, callback: o.done, 'error-callback': o.fail });
            },
        },
        recaptcha: {
            src: function (o) {
                return (
                    'https://www.google.com/recaptcha/api.js?render=explicit&onload=pannierCaptchaReady' +
                    (o.lang ? '&hl=' + encodeURIComponent(o.lang) : '')
                );
            },
            api: function () {
                return w.grecaptcha;
            },
            render: function (api, el, o) {
                api.render(el, { sitekey: o.key, callback: o.done, 'error-callback': o.fail });
            },
        },
        // Version 3 draws no box: a token is asked for when the form is
        // sent, and put in a hidden input of the widget's element.
        'recaptcha-v3': {
            src: function (o) {
                return (
                    'https://www.google.com/recaptcha/api.js?render=' +
                    encodeURIComponent(o.key) +
                    '&onload=pannierCaptchaReady' +
                    (o.lang ? '&hl=' + encodeURIComponent(o.lang) : '')
                );
            },
            api: function () {
                return w.grecaptcha;
            },
            render: function (api, el, o) {
                var form = el.closest('form');
                var input = document.createElement('input');
                input.type = 'hidden';
                input.name = o.field;
                el.appendChild(input);
                if (!form) {
                    return;
                }
                form.addEventListener('submit', function (e) {
                    if (input.value || form.dataset.pannierCaptchaSending) {
                        return;
                    }
                    e.preventDefault();
                    form.dataset.pannierCaptchaSending = '1';
                    api.ready(function () {
                        api.execute(o.key, { action: 'submit' }).then(
                            function (token) {
                                input.value = token;
                                form.submit();
                            },
                            function () {
                                o.fail();
                                form.submit();
                            },
                        );
                    });
                });
            },
        },
    };

    var loading = null; // the provider whose script is on its way
    var ready = false;
    var waiting = [];

    function status(el, text) {
        var box = el.closest('.pannier-captcha');
        var line = box && box.querySelector('.pannier-captcha-status');
        if (line) {
            line.textContent = text;
        }
    }

    function draw(el) {
        if (el.dataset.pannierCaptchaDrawn) {
            return;
        }
        var name = el.getAttribute('data-pannier-captcha');
        var p = providers[name];
        if (!p) {
            return; // An application's own provider draws its own widget.
        }
        el.dataset.pannierCaptchaDrawn = '1';
        var unavailable = el.getAttribute('data-unavailable') || '';
        var o = {
            key: el.getAttribute('data-sitekey') || '',
            field: el.getAttribute('data-field') || '',
            lang: el.getAttribute('data-language') || '',
            done: function () {
                status(el, '');
            },
            fail: function () {
                status(el, unavailable);
            },
        };
        if (ready) {
            try {
                p.render(p.api(), el, o);
            } catch (err) {
                o.fail();
            }
            return;
        }
        waiting.push(function () {
            try {
                p.render(p.api(), el, o);
            } catch (err) {
                o.fail();
            }
        });
        if (loading) {
            return;
        }
        loading = name;
        w.pannierCaptchaReady = function () {
            ready = true;
            var list = waiting;
            waiting = [];
            list.forEach(function (fn) {
                fn();
            });
        };
        var script = document.createElement('script');
        script.src = p.src(o);
        script.async = true;
        script.defer = true;
        var failed = function () {
            if (ready) {
                return;
            }
            waiting = [];
            document.querySelectorAll('[data-pannier-captcha]').forEach(function (other) {
                status(other, other.getAttribute('data-unavailable') || '');
            });
        };
        script.onerror = failed;
        // A script that loads but never calls back counts as not loaded.
        setTimeout(failed, 15000);
        document.head.appendChild(script);
    }

    function scan() {
        document.querySelectorAll('[data-pannier-captcha]').forEach(draw);
    }

    w.pannierCaptcha = { scan: scan };
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', scan);
    } else {
        scan();
    }
})();
