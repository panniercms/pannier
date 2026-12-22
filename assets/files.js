/* Pannier's files script for pannier::form (ADR 0034, phase 4).
 *
 * A form with a file field has data-pannier-files on its <form>, with
 * data-max-upload (bytes, all files together) and data-too-large, and each
 * file input has data-max-size, data-max-files, data-too-large and
 * data-too-many: the limits, and the messages in the visitor's language.
 * When a visitor chooses files, and again before the form is sent, this
 * script checks their number and sizes, so a visitor with a 30 MB file
 * learns it before waiting for the upload. A problem is written under the
 * input and in the form's status line, and the form is not sent.
 *
 * It only helps: the form works without it, and the server checks the
 * same limits and the files' types again. It reads no file's contents,
 * sets no cookie, sends nothing anywhere and needs no inline script.
 */
(function () {
    'use strict';
    var w = window;
    if (w.pannierFiles) {
        w.pannierFiles.scan();
        return;
    }

    // check returns the first problem with input's files, or "".
    function check(input) {
        var files = input.files || [];
        var most = parseInt(input.getAttribute('data-max-files'), 10) || 1;
        var size = parseInt(input.getAttribute('data-max-size'), 10) || 0;
        if (files.length > most) {
            return input.getAttribute('data-too-many') || '';
        }
        for (var i = 0; i < files.length; i++) {
            if (size > 0 && files[i].size > size) {
                return input.getAttribute('data-too-large') || '';
            }
        }
        return '';
    }

    // show writes message under input, or clears it, and ties it to the
    // input with aria-describedby and aria-invalid.
    function show(input, message) {
        var id = input.id + '-check';
        var p = document.getElementById(id);
        var described = (input.getAttribute('aria-describedby') || '').split(' ').filter(function (s) {
            return s && s !== id;
        });
        if (!message) {
            if (p) {
                p.parentNode.removeChild(p);
            }
            input.setAttribute('aria-describedby', described.join(' '));
            if (!input.hasAttribute('data-invalid')) {
                input.removeAttribute('aria-invalid');
            }
            return;
        }
        if (!p) {
            p = document.createElement('p');
            p.id = id;
            p.className = 'pannier-error';
            input.parentNode.insertBefore(p, input);
        }
        p.textContent = message;
        described.push(id);
        input.setAttribute('aria-describedby', described.join(' '));
        input.setAttribute('aria-invalid', 'true');
    }

    function status(form, message) {
        var s = form.querySelector('.pannier-files-status');
        if (s) {
            s.textContent = message;
        }
    }

    // checkForm checks every file input of form and the files' total, and
    // returns the first input with a problem, the form itself for the
    // total, or null.
    function checkForm(form) {
        var inputs = form.querySelectorAll('input[type="file"][data-max-size]');
        var first = null;
        var message = '';
        var total = 0;
        for (var i = 0; i < inputs.length; i++) {
            var problem = check(inputs[i]);
            show(inputs[i], problem);
            if (problem && !first) {
                first = inputs[i];
                message = problem;
            }
            var files = inputs[i].files || [];
            for (var j = 0; j < files.length; j++) {
                total += files[j].size;
            }
        }
        var most = parseInt(form.getAttribute('data-max-upload'), 10) || 0;
        if (!first && most > 0 && total > most) {
            first = form;
            message = form.getAttribute('data-too-large') || '';
        }
        status(form, message);
        return first;
    }

    function watch(form) {
        if (form.getAttribute('data-pannier-files-ready')) {
            return;
        }
        form.setAttribute('data-pannier-files-ready', '1');
        // An error the server sent stays on its input until the visitor
        // chooses again.
        var inputs = form.querySelectorAll('input[type="file"][aria-invalid="true"]');
        for (var i = 0; i < inputs.length; i++) {
            inputs[i].setAttribute('data-invalid', '1');
        }
        form.addEventListener('change', function (e) {
            var input = e.target;
            if (input && input.type === 'file' && input.hasAttribute('data-max-size')) {
                input.removeAttribute('data-invalid');
                checkForm(form);
            }
        });
        // In the capture phase, so a captcha's own submit handler does not
        // run for a form that is not sent.
        form.addEventListener(
            'submit',
            function (e) {
                var bad = checkForm(form);
                if (!bad) {
                    return;
                }
                e.preventDefault();
                e.stopImmediatePropagation();
                if (bad !== form && bad.focus) {
                    bad.focus();
                }
            },
            true,
        );
    }

    function scan() {
        var forms = document.querySelectorAll('form[data-pannier-files]');
        for (var i = 0; i < forms.length; i++) {
            watch(forms[i]);
        }
    }

    w.pannierFiles = { scan: scan };
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', scan);
    } else {
        scan();
    }
})();
