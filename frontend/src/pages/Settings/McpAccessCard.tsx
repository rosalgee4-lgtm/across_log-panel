import React, { useEffect, useState } from 'react';
import { Alert, Button, Card, Descriptions, Popconfirm, Space, Switch, Tag, Typography, message } from 'antd';
import { DeleteOutlined, KeyOutlined, RobotOutlined } from '@ant-design/icons';
import { settingsApi } from '../../api/index.ts';
import { McpSettings } from '../../api/types.ts';

const { Text, Paragraph } = Typography;

const formatTime = (iso: string) =>
  iso ? new Date(iso).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false }) : '-';

export const McpAccessCard: React.FC = () => {
  const [settings, setSettings] = useState<McpSettings | null>(null);
  // The plaintext token exists only in this state, right after it is generated.
  const [newToken, setNewToken] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    settingsApi.getMcp().then((res: any) => setSettings(res)).catch(console.error);
  }, []);

  // The request helper already shows the error toast; this only tracks the busy state.
  const run = async (action: () => Promise<void>) => {
    setBusy(true);
    try {
      await action();
    } catch (err) {
      console.error(err);
    } finally {
      setBusy(false);
    }
  };

  const handleToggle = (enabled: boolean) =>
    run(async () => {
      const res: any = await settingsApi.setMcpEnabled(enabled);
      setSettings(res);
      message.success(enabled ? 'AI 接入已启用' : 'AI 接入已停用');
    });

  const handleGenerate = () =>
    run(async () => {
      const res: any = await settingsApi.generateMcpToken();
      setSettings(res.settings);
      setNewToken(res.token);
      message.success('访问令牌已生成，请立即复制保存');
    });

  const handleRevoke = () =>
    run(async () => {
      const res: any = await settingsApi.revokeMcpToken();
      setSettings(res);
      setNewToken('');
      message.success('访问令牌已吊销，AI 接入已停用');
    });

  const endpoint = `${window.location.origin}${settings?.endpoint_path || '/mcp'}`;
  const tokenForSnippet = newToken || '<访问令牌>';
  const cliSnippet = `claude mcp add --transport http access-log ${endpoint} --header "Authorization: Bearer ${tokenForSnippet}"`;
  const jsonSnippet = JSON.stringify(
    { mcpServers: { 'access-log': { type: 'http', url: endpoint, headers: { Authorization: `Bearer ${tokenForSnippet}` } } } },
    null,
    2
  );

  return (
    <Card className="account-form-card mcp-form-card" bordered={false}>
      <div className="form-section-heading">
        <span className="section-icon section-purple"><RobotOutlined /></span>
        <div>
          <h3>AI 接入 (MCP)</h3>
          <p>让 AI 助手通过 MCP 协议只读查询访问日志。默认关闭，使用独立的访问令牌。</p>
        </div>
      </div>

      <Alert
        type="warning"
        showIcon
        style={{ marginBottom: 20 }}
        message="启用前请确认"
        description="持有令牌的 AI 客户端可以查询全部访问日志，查询结果会发送给它所使用的模型服务商。所有调用都会记入审计日志，用户名显示为 mcp。"
      />

      <Descriptions column={1} size="small" colon={false} className="mcp-descriptions">
        <Descriptions.Item label="启用状态">
          <Space>
            <Switch
              checked={!!settings?.enabled}
              disabled={!settings?.has_token}
              loading={busy}
              onChange={handleToggle}
              aria-label="启用 AI 接入"
            />
            <Text type="secondary">
              {settings?.enabled ? '已启用' : settings?.has_token ? '已停用' : '请先生成访问令牌'}
            </Text>
          </Space>
        </Descriptions.Item>
        <Descriptions.Item label="接口地址">
          <Text code copyable>{endpoint}</Text>
        </Descriptions.Item>
        <Descriptions.Item label="访问令牌">
          {settings?.has_token ? (
            <Text>
              <Text code>alat_••••{settings.token_hint}</Text>
              <Text type="secondary"> 生成于 {formatTime(settings.token_created_at)}（UTC+8）</Text>
            </Text>
          ) : (
            <Text type="secondary">尚未生成</Text>
          )}
        </Descriptions.Item>
        <Descriptions.Item label="可用工具">
          <Space size={[4, 6]} wrap>
            {(settings?.tools || []).map((tool) => (
              <Tag key={tool} bordered={false}>{tool}</Tag>
            ))}
            <Text type="secondary">全部只读</Text>
          </Space>
        </Descriptions.Item>
      </Descriptions>

      {newToken && (
        <Alert
          type="success"
          showIcon
          style={{ marginTop: 20 }}
          message="新的访问令牌（只显示这一次）"
          description={
            <Paragraph copyable={{ text: newToken }} style={{ margin: 0, fontFamily: 'var(--mono)', wordBreak: 'break-all' }}>
              {newToken}
            </Paragraph>
          }
        />
      )}

      <div className="mcp-snippets">
        <Text type="secondary">Claude Code 命令行接入：</Text>
        <Paragraph copyable={{ text: cliSnippet }} className="mcp-snippet">{cliSnippet}</Paragraph>
        <Text type="secondary">其他支持 MCP 的客户端（JSON 配置）：</Text>
        <Paragraph copyable={{ text: jsonSnippet }} className="mcp-snippet">{jsonSnippet}</Paragraph>
      </div>

      <Space className="settings-actions" wrap>
        {settings?.has_token && (
          <Popconfirm
            title="吊销访问令牌？"
            description="AI 接入会同时停用，已配置的客户端将无法连接。"
            okText="吊销"
            cancelText="取消"
            okButtonProps={{ danger: true }}
            onConfirm={handleRevoke}
          >
            <Button danger icon={<DeleteOutlined />} loading={busy}>吊销令牌</Button>
          </Popconfirm>
        )}
        {settings?.has_token ? (
          <Popconfirm
            title="重新生成访问令牌？"
            description="旧令牌会立即失效，已配置的客户端需要换成新令牌。"
            okText="重新生成"
            cancelText="取消"
            onConfirm={handleGenerate}
          >
            <Button type="primary" icon={<KeyOutlined />} loading={busy}>重新生成令牌</Button>
          </Popconfirm>
        ) : (
          <Button type="primary" icon={<KeyOutlined />} loading={busy} onClick={handleGenerate}>生成访问令牌</Button>
        )}
      </Space>
    </Card>
  );
};
