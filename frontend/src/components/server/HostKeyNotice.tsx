/*
  Copyright © 2026 Alexey Shulutkov <github@shulutkov.ru>

  Licensed under the Apache License, Version 2.0 (the "License");
  you may not use this file except in compliance with the License.
  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing, software
  distributed under the License is distributed on an "AS IS" BASIS,
  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
  See the License for the specific language governing permissions and
  limitations under the License.
*/

import {useState} from 'react';
import {useTranslation} from 'react-i18next';
import {ShieldAlert, ShieldCheck} from 'lucide-react';
import {toast} from 'sonner';
import {trustServerHostKey} from '@/services/servers';
import {cn} from '@/lib/utils';

type Props = {
    serverId: string;
    /** The message of a connection the server answered with another host key than the recorded one. */
    mismatch?: string;
    /** Fingerprint of the recorded key; empty until the first connection recorded one. */
    fingerprint?: string;
    onChanged: () => void | Promise<void>;
};

const smallSecondary = 'rounded-lg px-3 py-1 text-xs font-medium transition-colors bg-muted text-muted-foreground border border-border hover:bg-secondary disabled:opacity-50 disabled:cursor-not-allowed';
const smallPrimary = 'rounded-lg px-3 py-1 text-xs font-medium bg-sky-100 text-sky-700 border border-sky-200 hover:bg-sky-200 disabled:opacity-50 disabled:cursor-not-allowed';

/**
 * The SSH host key recorded for a server, and the way past a mismatch: the
 * connection stays refused until the key the server presents now is recorded
 * by hand.
 */
export function HostKeyNotice({serverId, mismatch, fingerprint, onChanged}: Props) {
    const {t} = useTranslation();
    const [confirming, setConfirming] = useState(false);
    const [busy, setBusy] = useState(false);

    const trust = async () => {
        setBusy(true);
        try {
            if (await trustServerHostKey(serverId)) {
                setConfirming(false);
                toast.success(t('servers.hostKeyTrusted'));
                await onChanged();
            }
        } catch (error) {
            toast.error(error instanceof Error ? error.message : t('servers.hostKeyTrustError'));
        } finally {
            setBusy(false);
        }
    };

    return (
        <div className={cn(
            'rounded-lg border p-3 text-xs',
            mismatch
                ? 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                : 'border-border bg-muted/50 text-muted-foreground dark:border-white/10 dark:text-zinc-400',
        )}>
            <div className="flex items-center justify-between gap-3">
                <span className="flex min-w-0 items-center gap-2">
                    {mismatch ? <ShieldAlert size={16} className="shrink-0"/> : <ShieldCheck size={16} className="shrink-0"/>}
                    <span className="min-w-0 break-all">
                        <span className="font-medium">{t('servers.hostKey')}: </span>
                        {fingerprint ? <span className="font-mono">{fingerprint}</span> : t('servers.hostKeyNone')}
                    </span>
                </span>
                <button type="button" disabled={busy} onClick={() => setConfirming(true)} className={cn('shrink-0', smallSecondary)}>
                    {t('servers.hostKeyRecordNew')}
                </button>
            </div>
            {mismatch && (
                <>
                    <p className="mt-2">{t('servers.hostKeyMismatch')}</p>
                    <p className="mt-1 whitespace-pre-wrap break-words font-mono opacity-80">{mismatch}</p>
                </>
            )}
            {confirming && (
                <div className="mt-3 space-y-2 border-t border-current/20 pt-3">
                    <p>{t('servers.hostKeyVerify')}</p>
                    <div className="flex justify-end gap-2">
                        <button type="button" disabled={busy} onClick={() => setConfirming(false)} className={smallSecondary}>{t('common.cancel')}</button>
                        <button type="button" disabled={busy} onClick={() => void trust()} className={smallPrimary}>{t('servers.hostKeyRecordPresented')}</button>
                    </div>
                </div>
            )}
        </div>
    );
}
