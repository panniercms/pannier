import { Lock } from 'lucide-react';
import { useForm } from '@inertiajs/react';
import type { ReactNode } from 'react';

import { Button, Field, cardClass, describedBy, inputClass } from '@/components/ui';
import { formatDate } from '@/lib/format';
import { t, type MessageKey } from '@/lib/i18n';
import type { MailPage, MailSettings } from '@/types';

// The Mail tool's connection fields (ADR 0035): the kind, then SMTP's or a
// provider's fields and the secret, shared by the main connection on the
// Settings tab and the backup connection on its own tab. A field the
// server's environment sets is locked and names its variable.

// ConnectionInfo is what the fields need to know: a MailPage, or the backup
// tab's equivalent with nothing locked.
export type ConnectionInfo = Pick<
    MailPage,
    'locked' | 'kinds' | 'offer' | 'ports' | 'privateHosts' | 'helo' | 'secret'
> & { settings: Pick<MailSettings, 'kind'> };

export type MailForm = ReturnType<typeof useMailForm>;

// useMailForm is the page's form: the settings, a new secret (empty keeps
// the saved one) and whether to remove the saved one.
export function useMailForm(url: string, settings: MailSettings) {
    return useForm('put', url, {
        ...settings,
        port: (settings.port || '') as number | '',
        secret: '',
        remove_secret: false,
    });
}

export function Section({ title, intro, children }: { title: string; intro?: ReactNode; children: ReactNode }) {
    return (
        <section className={`${cardClass} space-y-4 p-4 sm:p-5`}>
            <div>
                <h2 className="text-[14px] font-semibold">{title}</h2>
                {intro && <p className="mt-0.5 text-[13px] text-muted">{intro}</p>}
            </div>
            {children}
        </section>
    );
}

export function defaultPort(encryption: string): number {
    return encryption === 'tls' ? 465 : encryption === 'none' ? 25 : 587;
}

// Locked marks a field the server's environment sets.
export function lockedHint(mail: ConnectionInfo, field: string): { locked: boolean; help?: string } {
    const variable = mail.locked[field];
    return variable ? { locked: true, help: t('mail.locked', { variable }) } : { locked: false };
}

export function LockMark({ locked }: { locked: boolean }) {
    return locked ? <Lock className="size-3 self-center text-subtle" aria-hidden /> : null;
}

const kindNotes: Record<string, MessageKey> = {
    '': 'mail.kind.noneNote',
    smtp: 'mail.kind.smtpNote',
    resend: 'mail.kind.resendNote',
    ses: 'mail.kind.sesNote',
    postmark: 'mail.kind.postmarkNote',
    mailgun: 'mail.kind.mailgunNote',
    app: 'mail.kind.appNote',
};

// kindLabel names a connection kind.
export function kindLabel(kind: string): string {
    switch (kind) {
        case 'smtp':
            return t('mail.kind.smtp');
        case 'resend':
            return t('mail.kind.resend');
        case 'ses':
            return t('mail.kind.ses');
        case 'postmark':
            return t('mail.kind.postmark');
        case 'mailgun':
            return t('mail.kind.mailgun');
        case 'app':
            return t('mail.kind.app');
    }
    return kind;
}

export function Connection({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const kind = lockedHint(mail, 'kind');
    const d = form.data;
    return (
        <Section title={t('mail.connection')} intro={t(kindNotes[d.kind] ?? 'mail.kind.noneNote')}>
            <Field
                id="mail-kind"
                label={t('mail.field.kind')}
                help={kind.help}
                error={form.errors.kind}
                hint={<LockMark locked={kind.locked} />}
            >
                <select
                    id="mail-kind"
                    className={inputClass}
                    value={d.kind}
                    disabled={!editable || kind.locked}
                    aria-describedby={describedBy('mail-kind', kind.help, form.errors.kind)}
                    onChange={(e) => form.setData('kind', e.target.value)}
                >
                    <option value="">{t('mail.kind.none')}</option>
                    {mail.kinds.map((k) => (
                        <option key={k} value={k}>
                            {kindLabel(k)}
                        </option>
                    ))}
                </select>
            </Field>
            {d.kind === 'smtp' && <SMTPFields mail={mail} form={form} editable={editable} />}
            {d.kind === 'ses' && <SESFields mail={mail} form={form} editable={editable} />}
            {d.kind === 'postmark' && (
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="message_stream"
                    label={t('mail.field.message_stream')}
                    // i18n-ignore: Postmark's default stream's name
                    placeholder="outbound"
                    help={t('mail.streamHelp')}
                />
            )}
            {d.kind === 'mailgun' && <MailgunFields mail={mail} form={form} editable={editable} />}
            {d.kind === 'app' && <AppFields mail={mail} form={form} editable={editable} />}
            {d.kind !== '' && d.kind !== 'app' && <SecretField mail={mail} form={form} editable={editable} />}
        </Section>
    );
}

export function TextField({
    mail,
    form,
    editable,
    field,
    label,
    type = 'text',
    placeholder,
    autoComplete = 'off',
    help,
}: {
    mail: ConnectionInfo;
    form: MailForm;
    editable: boolean;
    field:
        | 'host'
        | 'username'
        | 'helo'
        | 'from_address'
        | 'from_name'
        | 'reply_to'
        | 'access_key_id'
        | 'configuration_set'
        | 'message_stream'
        | 'domain';
    label: string;
    type?: string;
    placeholder?: string;
    autoComplete?: string;
    help?: string;
}) {
    const lock = lockedHint(mail, field);
    const id = `mail-${field}`;
    const error = form.errors[field];
    const shownHelp = lock.help ?? help;
    return (
        <Field id={id} label={label} help={shownHelp} error={error} hint={<LockMark locked={lock.locked} />}>
            <input
                id={id}
                type={type}
                autoComplete={autoComplete}
                spellCheck={false}
                className={inputClass}
                value={form.data[field]}
                placeholder={placeholder}
                disabled={!editable || lock.locked}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(id, shownHelp, error)}
                onChange={(e) => form.setData(field, e.target.value)}
            />
        </Field>
    );
}

function SMTPFields({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const d = form.data;
    const port = lockedHint(mail, 'port');
    const encryption = lockedHint(mail, 'encryption');
    const portHelp =
        port.help ?? (mail.privateHosts ? undefined : t('mail.portHelp', { ports: mail.ports.join(', ') }));
    return (
        <>
            <TextField
                mail={mail}
                form={form}
                editable={editable}
                field="host"
                label={t('mail.field.host')}
                // i18n-ignore: an example host name
                placeholder="smtp.example.com"
                help={mail.privateHosts ? undefined : t('mail.hostHelp')}
            />
            <div className="grid items-start gap-5 sm:grid-cols-2">
                <Field
                    id="mail-port"
                    label={t('mail.field.port')}
                    help={portHelp}
                    error={form.errors.port}
                    hint={<LockMark locked={port.locked} />}
                >
                    <input
                        id="mail-port"
                        type="number"
                        inputMode="numeric"
                        min={1}
                        max={65535}
                        className={inputClass}
                        value={d.port}
                        placeholder={String(defaultPort(d.encryption))}
                        disabled={!editable || port.locked}
                        aria-invalid={form.errors.port ? true : undefined}
                        aria-describedby={describedBy('mail-port', portHelp, form.errors.port)}
                        onChange={(e) => form.setData('port', e.target.value === '' ? '' : Number(e.target.value))}
                    />
                </Field>
                <Field
                    id="mail-encryption"
                    label={t('mail.field.encryption')}
                    help={encryption.help ?? t(`mail.encryption.${d.encryption}Help` as MessageKey)}
                    error={form.errors.encryption}
                    hint={<LockMark locked={encryption.locked} />}
                >
                    <select
                        id="mail-encryption"
                        className={inputClass}
                        value={d.encryption}
                        disabled={!editable || encryption.locked}
                        onChange={(e) => form.setData('encryption', e.target.value)}
                    >
                        <option value="starttls">{t('mail.encryption.starttls')}</option>
                        <option value="tls">{t('mail.encryption.tls')}</option>
                        <option value="none">{t('mail.encryption.none')}</option>
                    </select>
                </Field>
            </div>
            <div className="grid items-start gap-5 sm:grid-cols-2">
                <Field id="mail-auth" label={t('mail.field.auth')} error={form.errors.auth}>
                    <select
                        id="mail-auth"
                        className={inputClass}
                        value={d.auth}
                        disabled={!editable}
                        onChange={(e) => form.setData('auth', e.target.value)}
                    >
                        <option value="auto">{t('mail.auth.auto')}</option>
                        <option value="plain">{t('mail.auth.plain')}</option>
                        <option value="login">{t('mail.auth.login')}</option>
                        <option value="cram-md5">{t('mail.auth.cramMD5')}</option>
                        <option value="none">{t('mail.auth.none')}</option>
                    </select>
                </Field>
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="username"
                    label={t('mail.field.username')}
                    autoComplete="off"
                />
            </div>
            <TextField
                mail={mail}
                form={form}
                editable={editable}
                field="helo"
                label={t('mail.field.helo')}
                placeholder={mail.helo}
                help={t('mail.heloHelp')}
            />
        </>
    );
}

// SESFields are Amazon SES's region, access key ID and configuration set.
// Left empty, they come from the server's AWS settings or its IAM role.
function SESFields({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const errors: Record<string, string | undefined> = form.errors;
    return (
        <>
            <Field
                id="mail-region"
                label={t('mail.field.sesRegion')}
                help={t('mail.sesRegionHelp')}
                error={errors.region}
            >
                <input
                    id="mail-region"
                    type="text"
                    autoComplete="off"
                    spellCheck={false}
                    className={inputClass}
                    value={form.data.region}
                    // i18n-ignore: an example AWS region
                    placeholder="eu-west-1"
                    disabled={!editable}
                    aria-invalid={errors.region ? true : undefined}
                    aria-describedby={describedBy('mail-region', t('mail.sesRegionHelp'), errors.region)}
                    onChange={(e) => form.setData('region', e.target.value)}
                />
            </Field>
            <div className="grid items-start gap-5 sm:grid-cols-2">
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="access_key_id"
                    label={t('mail.field.access_key_id')}
                    help={t('mail.keyIDHelp')}
                />
                <TextField
                    mail={mail}
                    form={form}
                    editable={editable}
                    field="configuration_set"
                    label={t('mail.field.configuration_set')}
                    help={t('mail.configurationSetHelp')}
                />
            </div>
        </>
    );
}

// MailgunFields are Mailgun's sending domain and region.
function MailgunFields({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const errors: Record<string, string | undefined> = form.errors;
    return (
        <div className="grid items-start gap-5 sm:grid-cols-2">
            <TextField
                mail={mail}
                form={form}
                editable={editable}
                field="domain"
                label={t('mail.field.domain')}
                // i18n-ignore: an example sending domain
                placeholder="mg.example.com"
            />
            <Field id="mail-region" label={t('mail.field.mailgunRegion')} error={errors.region}>
                <select
                    id="mail-region"
                    className={inputClass}
                    value={form.data.region || 'us'}
                    disabled={!editable}
                    onChange={(e) => form.setData('region', e.target.value)}
                >
                    <option value="us">{t('mail.region.us')}</option>
                    <option value="eu">{t('mail.region.eu')}</option>
                </select>
            </Field>
        </div>
    );
}

// AppFields choose one of the application's own mailers.
function AppFields({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const errors: Record<string, string | undefined> = form.errors;
    return (
        <Field id="mail-mailer" label={t('mail.field.mailer')} error={errors.mailer}>
            <select
                id="mail-mailer"
                className={inputClass}
                value={form.data.mailer}
                disabled={!editable}
                onChange={(e) => form.setData('mailer', e.target.value)}
            >
                <option value="">{t('mail.chooseMailer')}</option>
                {mail.offer.map((name) => (
                    <option key={name} value={name}>
                        {t('mail.appMailerName', { name })}
                    </option>
                ))}
            </select>
        </Field>
    );
}

// secretFields name the field of each kind's secret, as the server does.
const secretFields: Record<string, { field: string; label: MessageKey }> = {
    smtp: { field: 'smtp_password', label: 'mail.field.smtp_password' },
    resend: { field: 'resend_key', label: 'mail.field.resend_key' },
    ses: { field: 'ses_secret', label: 'mail.field.ses_secret' },
    postmark: { field: 'postmark_token', label: 'mail.field.postmark_token' },
    mailgun: { field: 'mailgun_key', label: 'mail.field.mailgun_key' },
};

// SecretField takes a new password or API key. Empty keeps the saved one;
// Remove takes it away when saved.
function SecretField({ mail, form, editable }: { mail: ConnectionInfo; form: MailForm; editable: boolean }) {
    const d = form.data;
    const secret = secretFields[d.kind] ?? secretFields.smtp;
    const field = secret.field;
    const lock = lockedHint(mail, field);
    const sameKind = d.kind === mail.settings.kind;
    const saved = sameKind && (mail.secret.state === 'set' || mail.secret.state === 'previous_key') && !d.remove_secret;
    const label = t(secret.label);
    let help: string | undefined = lock.help;
    if (!help && saved) {
        help = mail.secret.hint
            ? t('mail.secret.savedHint', {
                  hint: mail.secret.hint,
                  when: formatDate(mail.secret.setAt),
                  name: mail.secret.setBy,
              })
            : t('mail.secret.saved', { when: formatDate(mail.secret.setAt), name: mail.secret.setBy });
    }
    if (!help && sameKind && mail.secret.state === 'unreadable') {
        help = t('mail.secret.unreadable');
    }
    const errors: Record<string, string | undefined> = form.errors;
    const error = errors[field] ?? errors.secret;
    return (
        <Field id="mail-secret" label={label} help={help} error={error} hint={<LockMark locked={lock.locked} />}>
            <div className="flex gap-2">
                <input
                    id="mail-secret"
                    type="password"
                    autoComplete="new-password"
                    className={inputClass}
                    value={d.secret}
                    placeholder={saved ? t('mail.secret.keep') : ''}
                    disabled={!editable || lock.locked}
                    aria-invalid={error ? true : undefined}
                    aria-describedby={describedBy('mail-secret', help, error)}
                    onChange={(e) =>
                        form.setData((prev) => ({ ...prev, secret: e.target.value, remove_secret: false }))
                    }
                />
                {editable && !lock.locked && saved && (
                    <Button
                        tone="secondary"
                        onClick={() => form.setData((prev) => ({ ...prev, secret: '', remove_secret: true }))}
                    >
                        {t('mail.secret.remove')}
                    </Button>
                )}
            </div>
            {d.remove_secret && <p className="text-[13px] text-warning">{t('mail.secret.removing')}</p>}
        </Field>
    );
}
