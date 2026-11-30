export interface CloudflareSettings {
  AccountID: string;
  TunnelID: string;
  ZoneID: string;
  ZoneName: string;
  /** fixed name of the connector container */
  CloudflaredContainer: string;
  HasToken: boolean;
  Configured: boolean;
  TunnelName?: string;
}

export interface CloudflareSettingsPayload {
  /** leave empty to keep the stored token */
  APIToken: string;
  AccountID: string;
  /** leave empty to let Portainer create a new tunnel */
  TunnelID: string;
  ZoneID: string;
}

export interface CloudflareRoute {
  Hostname: string;
  Service: string;
  /** skip TLS verification of an HTTPS origin (self-signed certificates) */
  NoTLSVerify?: boolean;
}

export interface CloudflareRoutePayload {
  Subdomain: string;
  Service: string;
  NoTLSVerify?: boolean;
}

export interface CloudflareRouteUpdatePayload {
  Hostname: string;
  Service: string;
  NoTLSVerify: boolean;
}

export type TunnelStatusValue = 'inactive' | 'healthy' | 'degraded' | 'down';

export interface TunnelStatus {
  ID: string;
  Name: string;
  Status: TunnelStatusValue;
  Connections: number;
}

export interface ConnectorStartPayload {
  EndpointID: number;
  Replace: boolean;
}

export type ConnectorStartResult =
  | { status: 'started'; ContainerName: string; Network: string }
  | { status: 'exists' };
