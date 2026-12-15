import React, { useEffect, useRef, useState } from 'react';
import { Alert, Button, Card, Descriptions, Popconfirm, Progress, Select, Space, Switch, Typography, message } from 'antd';
import { DeleteOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { settingsApi } from '../../api/index.ts';
import { RollupStatus } from '../../api/types.ts';
import { formatNumber } from '../../utils/dayjs.ts';

const { Text } = Typography;

const DAY_OPTIONS = [7, 30, 90, 180, 365].map((d) => ({ value: d, label: `最近 ${d} 天` }));

const formatBytes = (bytes: number) => {
  if (bytes >= 1 << 30) return `${(bytes / (1 << 30)).toFixed(2)} GB`;
  if (bytes >= 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
  return `${Math.max(bytes / 1024, 0).toFixed(0)} KB`;
};

export const RollupCard: React.FC = () => {
  const [status, setStatus] = useState<RollupStatus | null>(null);
  const [days, setDays] = useState(30);
  const [busy, setBusy] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>();

  const apply = (res: RollupStatus) => {
    setStatus(res);
    if (res.backfill_days > 0) setDays(res.backfill_days);
  };

  useEffect(() => {
    let stopped = false;
    const poll = async () => {
      let next = 30000;
      try {
        const res: any = await settingsApi.getRollup();
        if (stopped) return;
        setStatus(res);
        // While it is still catching up, follow the progress closely.
        if (res.enabled && (res.pending_hours > 0 || res.working)) next = 4000;
      } catch (err) {
        console.error(err);
      }
      if (!stopped) timer.current = setTimeout(poll, next);
    };
    settingsApi.getRollup().then((res: any) => !stopped && apply(res)).catch(console.error).finally(() => {
      if (!stopped) timer.current = setTimeout(poll, 4000);
    });
    return () => {
      stopped = true;
      clearTimeout(timer.current);
    };
  }, []);

  const run = async (action: () => Promise<any>, done: string) => {
    setBusy(true);
    try {
      apply(await action());
      message.success(done);
    } catch (err) {
      console.error(err);
    } finally {
      setBusy(false);
    }
  };

  const enabled = !!status?.enabled;
  const total = (status?.done_hours ?? 0) + (status?.pending_hours ?? 0);
  const percent = total > 0 ? Math.floor(((status?.done_hours ?? 0) / total) * 100) : 0;
  const totalBytes = (status?.tables || []).reduce((sum, t) => sum + t.bytes, 0);
  const totalRows = (status?.tables || []).reduce((sum, t) => sum + t.rows, 0);

  return (
    <Card className="account-form-card rollup-form-card" bordered={false}>
      <div className="form-section-heading">
        <span className="section-icon section-orange"><ThunderboltOutlined /></span>
        <div>
          <h3>预聚合加速</h3>
          <p>按小时把访问日志汇总成两张小表，长时间范围的总览、趋势和排行不必再扫描全部原始日志。默认关闭。</p>
        </div>
      </div>

      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 20 }}
        message="开启后面板会做什么"
        description={
          <ul className="rollup-notes">
            <li>在 ClickHouse 的 default 库里创建三张表（access_log_rollup_host / _node / _state），数据库账号需要有建表和写入权限。</li>
            <li>每个整点小时结束 10 分钟后汇总一次；首次开启会从最近的小时往前回填，期间会持续占用一部分数据库资源。</li>
            <li>不改动原始日志表，也不挂物化视图，不影响日志写入；查不到汇总时自动退回原始查询。</li>
            <li>走汇总的查询里，请求数和按请求数的排行是精确的；UID 数和 IP 数是估算值（总览、趋势、节点误差在 1% 以内，域名排行通常约 1%、最大约 4%）。</li>
          </ul>
        }
      />

      <Descriptions column={1} size="small" colon={false} className="mcp-descriptions">
        <Descriptions.Item label="启用状态">
          <Space wrap>
            <Switch
              checked={enabled}
              loading={busy}
              aria-label="启用预聚合"
              onChange={(on) => run(() => settingsApi.setRollup({ enabled: on, backfill_days: days }), on ? '预聚合已启用，开始回填' : '预聚合已停用')}
            />
            <Text type="secondary">{enabled ? '已启用' : '已停用（查询全部走原始日志）'}</Text>
          </Space>
        </Descriptions.Item>
        <Descriptions.Item label="回填范围">
          <Space wrap>
            <Select
              value={days}
              options={DAY_OPTIONS}
              style={{ width: 140 }}
              aria-label="回填范围"
              onChange={(value) => {
                setDays(value);
                if (enabled) run(() => settingsApi.setRollup({ enabled: true, backfill_days: value }), '回填范围已更新');
              }}
            />
            <Text type="secondary">只汇总并使用这段时间内的数据，更早的范围仍查原始日志</Text>
          </Space>
        </Descriptions.Item>
        {enabled && (
          <Descriptions.Item label="汇总进度">
            <div style={{ width: '100%' }}>
              <Progress percent={percent} size="small" status={status?.pending_hours ? 'active' : 'success'} />
              <Text type="secondary">
                已完成 {formatNumber(status?.done_hours)} 小时
                {status?.pending_hours ? `，还剩 ${formatNumber(status.pending_hours)} 小时` : '，已全部完成'}
                {status?.working ? '（正在汇总）' : ''}
              </Text>
            </div>
          </Descriptions.Item>
        )}
        {status?.covered_from && (
          <Descriptions.Item label="已覆盖">
            <Text>{status.covered_from} 至 {status.covered_to}（UTC+8）</Text>
          </Descriptions.Item>
        )}
        {totalRows > 0 && (
          <Descriptions.Item label="占用空间">
            <Text>{formatBytes(totalBytes)}，共 {formatNumber(totalRows)} 行</Text>
          </Descriptions.Item>
        )}
      </Descriptions>

      {status?.last_error && (
        <Alert
          type="error"
          showIcon
          style={{ marginTop: 16 }}
          message="最近一次汇总失败，稍后会自动重试"
          description={<pre style={{ margin: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}>{status.last_error}</pre>}
        />
      )}
      {enabled && status?.tables_ready && !status.timezone_aligned && (
        <Alert
          type="warning"
          showIcon
          style={{ marginTop: 16 }}
          message="ClickHouse 服务器时区的偏移不是整小时，汇总表无法用于查询，所有查询仍走原始日志。"
        />
      )}

      <Space className="settings-actions" wrap style={{ marginTop: 20 }}>
        <Popconfirm
          title="删除预聚合表？"
          description="会停用预聚合并删除三张汇总表。原始日志不受影响，之后可以重新开启并回填。"
          okText="删除"
          cancelText="取消"
          okButtonProps={{ danger: true }}
          onConfirm={() => run(() => settingsApi.dropRollup(), '预聚合表已删除')}
        >
          <Button danger icon={<DeleteOutlined />} loading={busy} disabled={!status?.tables?.length && !enabled}>删除预聚合表</Button>
        </Popconfirm>
      </Space>
    </Card>
  );
};
