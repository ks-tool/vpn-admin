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

import * as AppBindings from '../../wailsjs/go/main/App';
import {get, post, put} from './api';
import {getCurrentApiMode} from './apiMode';
import {bindingsClient} from './bindingsClient';
import {throwIfPassphraseRequired} from './sshErrors';
import {reportError} from './errorReporting';
import type {HostInfo, ResourceMetrics, ResourceMetricsHistory, Server, ServerInfo, SSHConfig, SystemHistory} from '@/types';

// What is sent to create or edit a server. It is the only direction secrets
// travel: a server comes back without them (ServerView).
export interface ServerInput {
    name: string;
    info?: ServerInfo;
    ssh: SSHConfig;
    agent: {addr: string};
    /** Omitted keeps the agent's TLS material as stored; false drops it, so the agent is reached through the SSH tunnel only. */
    agentTls?: boolean;
}

/**
 * Get the appropriate client based on current API mode
 */
function getClient() {
    return getCurrentApiMode() === 'bindings' ? bindingsClient : null;
}

/**
 * Get all servers
 */
export async function listServers(): Promise<Server[] | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.listServers();
        if (error) {
            reportError('fetch-servers', 'Failed to fetch servers', error);
            return null;
        }
        return data as unknown as Server[];
    }

    const {data, error} = await get<Server[]>('/servers/');
    if (error) {
        reportError('fetch-servers', 'Failed to fetch servers', error);
        return null;
    }
    return data;
}

export async function createServer(input: ServerInput): Promise<Server | null> {
    if (getCurrentApiMode() === 'bindings') {
        try {
            return await AppBindings.CreateServer(input as never) as unknown as Server;
        } catch (error) {
            const message = error instanceof Error ? error.message : String(error);
            throwIfPassphraseRequired(message);
            throw new Error(message);
        }
    }
    const {data, error} = await post<Server, ServerInput>('/servers', input);
    if (error) {
        throwIfPassphraseRequired(error);
        throw new Error(error);
    }
    return data;
}

/**
 * Update an existing server
 */
export async function updateServer(serverId: string, input: ServerInput): Promise<Server | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.updateServer(serverId, input);
        if (error) {
            throwIfPassphraseRequired(error);
            console.error(`Failed to update server ${serverId} (bindings):`, error);
            return null;
        }
        return data as unknown as Server;
    }

    const {data, error} = await put<Server, ServerInput>(`/servers/${serverId}`, input);
    if (error) {
        throwIfPassphraseRequired(error);
        console.error(`Failed to update server ${serverId}:`, error);
        return null;
    }
    return data;
}

export async function syncServer(serverId: string): Promise<boolean> {
    const client = getClient();

    if (client) {
        const {error} = await client.syncServer(serverId);
        if (error) {
            console.error(`Failed to sync server ${serverId} (bindings):`, error);
            return false;
        }
        return true;
    }

    const {error} = await post<void, undefined>(`/servers/${serverId}/sync`, undefined);
    if (error) {
        console.error(`Failed to sync server ${serverId}:`, error);
        return false;
    }
    return true;
}

/**
 * (Re)generate the CA, server and client mTLS certificates for a server's
 * agent and store them on the server record.
 */
export async function generateAgentTLS(serverId: string): Promise<Server | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.generateAgentTLS(serverId);
        if (error) {
            console.error(`Failed to generate agent TLS for ${serverId} (bindings):`, error);
            return null;
        }
        return data as unknown as Server;
    }

    const {data, error} = await post<Server, undefined>(`/servers/${serverId}/tls`, undefined);
    if (error) {
        console.error(`Failed to generate agent TLS for ${serverId}:`, error);
        return null;
    }
    return data;
}

/**
 * Drops the server's pinned SSH host key and pins the key it presents now.
 * The way past a host key mismatch, to be called only once the new key's
 * fingerprint has been checked by hand. Returns null if the server cannot be
 * connected to.
 */
export async function trustServerHostKey(serverId: string): Promise<Server | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.trustServerHostKey(serverId);
        if (error) {
            throwIfPassphraseRequired(error);
            console.error(`Failed to trust the host key of ${serverId} (bindings):`, error);
            return null;
        }
        return data as unknown as Server;
    }

    const {data, error} = await post<Server, undefined>(`/servers/${serverId}/ssh/host-key`, undefined);
    if (error) {
        throwIfPassphraseRequired(error);
        console.error(`Failed to trust the host key of ${serverId}:`, error);
        return null;
    }
    return data;
}

/**
 * Caches passphrase as the SSH key's passphrase for serverId for the
 * remainder of the current session (never persisted) and immediately
 * retries connecting. When applyToAll is true, the passphrase also becomes
 * the fallback tried for any other server's key that needs one.
 */
export async function unlockServerSSH(
    serverId: string,
    passphrase: string,
    applyToAll: boolean,
): Promise<boolean> {
    const client = getClient();
    const body = {passphrase, applyToAll};

    if (client) {
        const {error} = await client.unlockServerSSH(serverId, passphrase, applyToAll);
        if (error) {
            console.error(`Failed to unlock SSH key for ${serverId} (bindings):`, error);
            return false;
        }
        return true;
    }

    const {error} = await post<void, typeof body>(`/servers/${serverId}/ssh/unlock`, body);
    if (error) {
        console.error(`Failed to unlock SSH key for ${serverId}:`, error);
        return false;
    }
    return true;
}

/**
 * Fetch every host-level sample still retained in a server's agent's
 * in-memory ring buffer (up to 48h, oldest first) for charting. Returns null
 * if the agent is unreachable.
 */
export async function getServerMetricsHistory(serverId: string): Promise<SystemHistory | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.getServerMetricsHistory(serverId);
        if (error) {
            console.error(`Failed to fetch metrics history for server ${serverId} (bindings):`, error);
            return null;
        }
        return data as unknown as SystemHistory;
    }

    const {data, error} = await get<SystemHistory>(`/servers/${serverId}/metrics/history`);
    if (error) {
        console.error(`Failed to fetch metrics history for server ${serverId}:`, error);
        return null;
    }
    return data;
}

/**
 * Fetch an interface's retained per-peer samples (up to 48h, oldest first) for
 * charting. Returns null if the agent is unreachable or its provider keeps no
 * metrics.
 */
export async function getServerInterfaceMetricsHistory(serverId: string, interfaceId: string): Promise<ResourceMetricsHistory | null> {
    const client = getClient();
    if (client) {
        const {data, error} = await client.getServerInterfaceMetricsHistory(serverId, interfaceId);
        if (error) {
            console.error(`Failed to fetch interface metrics history for ${serverId}/${interfaceId} (bindings):`, error);
            return null;
        }
        return data as unknown as ResourceMetricsHistory;
    }
    const {data, error} = await get<ResourceMetricsHistory>(`/servers/${serverId}/interfaces/${interfaceId}/metrics/history`);
    if (error) {
        console.error(`Failed to fetch interface metrics history for ${serverId}/${interfaceId}:`, error);
        return null;
    }
    return data;
}

/**
 * Fetch an interface's current metrics: every peer with its traffic counters,
 * last activity and whether its provider counts it as online right now.
 * Returns null if the agent is unreachable or its provider keeps no metrics.
 */
export async function getServerInterfaceMetrics(serverId: string, interfaceId: string): Promise<ResourceMetrics | null> {
    const client = getClient();
    if (client) {
        const {data, error} = await client.getServerInterfaceMetrics(serverId, interfaceId);
        if (error) {
            console.error(`Failed to fetch interface metrics for ${serverId}/${interfaceId} (bindings):`, error);
            return null;
        }
        return data as unknown as ResourceMetrics;
    }
    const {data, error} = await get<ResourceMetrics>(`/servers/${serverId}/interfaces/${interfaceId}/metrics`);
    if (error) {
        console.error(`Failed to fetch interface metrics for ${serverId}/${interfaceId}:`, error);
        return null;
    }
    return data;
}

export async function getServerHostInfo(serverId: string): Promise<HostInfo | null> {
    const client = getClient();
    if (client) {
        const {data, error} = await client.getServerHostInfo(serverId);
        if (error) {
            console.error(`Failed to fetch host info for ${serverId} (bindings):`, error);
            return null;
        }
        return data as unknown as HostInfo;
    }
    const {data, error} = await get<HostInfo>(`/servers/${serverId}/host-info`);
    if (error) {
        console.error(`Failed to fetch host info for ${serverId}:`, error);
        return null;
    }
    return data;
}

/**
 * Agent health and migration state: 'ok', 'down', 'degraded', or 'unmanaged'
 * while migrated inventory waits for a v2 agent with the AWG provider.
 */
export type AgentStatus = 'ok' | 'down' | 'degraded' | 'unmanaged';

export async function getServerAgentStatus(serverId: string): Promise<AgentStatus | null> {
    const client = getClient();

    if (client) {
        const {data, error} = await client.getServerAgentStatus(serverId);
        if (error) {
            console.error(`Failed to fetch agent status for server ${serverId} (bindings):`, error);
            return null;
        }
        return data as AgentStatus;
    }

    const {data, error} = await get<{status: AgentStatus}>(`/servers/${serverId}/agent-status`);
    if (error) {
        console.error(`Failed to fetch agent status for server ${serverId}:`, error);
        return null;
    }
    return data.status;
}
