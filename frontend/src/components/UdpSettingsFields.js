import React from 'react';
import { Form, Input, InputNumber, Space } from 'antd';

// Form fields for exposing a UDP port outside the cluster. The backend creates
// a NodePort Service with externalTrafficPolicy=Local, so the app sees each
// client's real source address (needed for NAT hole punching). Such apps run a
// single replica, and pinning them to a node keeps the address stable.
const UdpSettingsFields = () => (
  <Form.Item
    label="UDP Exposure"
    help="Optional. Exposes a UDP port outside the cluster with client source addresses preserved. UDP apps run a single replica. Set UDP Port to 0 to remove."
  >
    <Space wrap>
      <Form.Item name="udp_port" label="UDP Port" style={{ margin: 0 }}>
        <InputNumber min={0} max={65535} placeholder="e.g. 9050" style={{ width: 120 }} />
      </Form.Item>
      <Form.Item
        name="udp_node_port"
        label="Node Port"
        tooltip="External port on the node (usually 30000-32767). Leave empty or 0 to let Kubernetes pick one; it is then kept across deploys."
        style={{ margin: 0 }}
      >
        <InputNumber min={0} max={65535} placeholder="auto" style={{ width: 120 }} />
      </Form.Item>
      <Form.Item
        name="node_name"
        label="Pin to Node"
        tooltip="Kubernetes node name. Traffic only reaches the pod through the node it runs on, so pin it to the node that clients (or the router's port forward) target."
        style={{ margin: 0 }}
      >
        <Input placeholder="any node" style={{ width: 160 }} />
      </Form.Item>
    </Space>
  </Form.Item>
);

// Form values for an app's current UDP settings.
export const udpFormValues = (app) => ({
  udp_port: app?.udp_port || undefined,
  udp_node_port: app?.udp_node_port || undefined,
  node_name: app?.node_name || '',
});

export default UdpSettingsFields;
