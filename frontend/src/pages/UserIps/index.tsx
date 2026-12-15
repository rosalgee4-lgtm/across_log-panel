import React, { useEffect, useState } from 'react';
import { Alert, Button, Card, Input, Select, Space, Statistic, Table, Tag, Tooltip, Typography } from 'antd';
import { CheckCircleFilled, EnvironmentOutlined, QuestionCircleOutlined, ReloadOutlined, WarningFilled } from '@ant-design/icons';
import { userIpApi } from '../../api/index.ts';
import { UserIpItem, UserIpResponse, UserIpSummary } from '../../api/types.ts';
import { TimeRangeSelector } from '../../components/TimeRangeSelector/index.tsx';
import { IPTag, UserTag } from '../../components/DrilldownTags/index.tsx';
import { formatNumber } from '../../utils/dayjs.ts';

const { Title } = Typography;

const SORT_OPTIONS = [
  { value: 'regions', label: '按省份数排序' },
  { value: 'ips', label: '按 IP 数排序' },
  { value: 'requests', label: '按请求数排序' },
  { value: 'last_seen', label: '按最近活跃排序' },
];

const MAX_REGION_TAGS = 4;

const percent = (part: number, whole: number) => (whole > 0 ? `${((part / whole) * 100).toFixed(1)}%` : '-');

export const UserIps: React.FC = () => {
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<UserIpResponse | null>(null);
  const [timeRange, setTimeRange] = useState<{ preset?: string; startTime?: string; endTime?: string }>({ preset: '24h' });
  // 'all' | 'cross' (cross-province by the main database) | 'confirmed' (both databases agree)
  const [scope, setScope] = useState<'all' | 'cross' | 'confirmed'>('all');
  const [region, setRegion] = useState<string | undefined>();
  const [uid, setUid] = useState('');
  const [sortBy, setSortBy] = useState('regions');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);

  const loadData = async () => {
    setLoading(true);
    try {
      const res: any = await userIpApi.list({
        preset: timeRange.preset,
        start_time: timeRange.startTime,
        end_time: timeRange.endTime,
        cross_only: scope !== 'all' ? 1 : undefined,
        confirmed_only: scope === 'confirmed' ? 1 : undefined,
        region,
        uid: uid || undefined,
        sort_by: sortBy,
        page,
        page_size: pageSize,
      });
      setResult(res);
    } catch (err) {
      console.error(err);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadData();
  }, [timeRange, scope, region, uid, sortBy, page, pageSize]);

  // Any filter change goes back to the first page.
  const withReset = <T,>(setter: (value: T) => void) => (value: T) => {
    setPage(1);
    setter(value);
  };

  const hasAlt = !!result?.ip_database?.alt;

  const columns = [
    {
      title: '用户 UID',
      key: 'user_id',
      render: (_: unknown, user: UserIpSummary) => (
        <Space size={6}>
          {user.cross_province &&
            (hasAlt && !user.cross_confirmed ? (
              <Tooltip title={`主库识别出 ${user.region_count} 个省份（${user.regions.map((r) => r.region).join('、')}），但第二个 IP 库没有确认其中至少两个，可能是归属识别偏差。展开可看每个 IP 的比对结果`}>
                <Tag className="cross-pending" style={{ marginInlineEnd: 0 }}>跨省 · 待确认</Tag>
              </Tooltip>
            ) : (
              <Tooltip title={`IP 分布在 ${user.region_count} 个省份：${user.regions.map((r) => r.region).join('、')}${hasAlt ? '。两个 IP 库一致确认' : ''}`}>
                <Tag color="volcano" style={{ marginInlineEnd: 0, fontWeight: 600 }}>跨省</Tag>
              </Tooltip>
            ))}
          <UserTag uid={user.user_id} />
        </Space>
      ),
    },
    {
      title: 'IP 归属省份',
      key: 'regions',
      render: (_: unknown, user: UserIpSummary) =>
        user.regions.length === 0 ? (
          <span style={{ color: 'var(--muted)' }}>无境内归属</span>
        ) : (
          <Space size={[4, 4]} wrap>
            {user.regions.slice(0, MAX_REGION_TAGS).map((r) => (
              <Tooltip key={r.region} title={`${r.ips} 个 IP，${formatNumber(r.requests)} 次请求（${percent(r.requests, user.requests)}）`}>
                <Tag bordered={false} style={{ marginInlineEnd: 0 }}>{r.region}</Tag>
              </Tooltip>
            ))}
            {user.regions.length > MAX_REGION_TAGS && (
              <Tooltip title={user.regions.slice(MAX_REGION_TAGS).map((r) => r.region).join('、')}>
                <Tag bordered={false} style={{ marginInlineEnd: 0 }}>+{user.regions.length - MAX_REGION_TAGS}</Tag>
              </Tooltip>
            )}
          </Space>
        ),
    },
    {
      title: 'IP 数',
      dataIndex: 'ip_count',
      key: 'ip_count',
      width: 90,
      render: (v: number) => formatNumber(v),
    },
    {
      title: '请求数',
      dataIndex: 'requests',
      key: 'requests',
      width: 130,
      render: (v: number) => <span style={{ fontWeight: 600 }}>{formatNumber(v)}</span>,
    },
    {
      title: '最近活跃 (UTC+8)',
      dataIndex: 'last_seen',
      key: 'last_seen',
      width: 190,
    },
  ];

  const ipColumns = (user: UserIpSummary) => [
    { title: '客户端 IP', dataIndex: 'ip', key: 'ip', render: (ip: string) => <IPTag ip={ip} /> },
    {
      title: '归属地',
      key: 'location',
      render: (_: unknown, item: UserIpItem) => (
        <Space size={6}>
          {item.region ? item.location : <span style={{ color: 'var(--muted)' }}>{item.location}</span>}
          {item.check === 'confirmed' && (
            <Tooltip title={`两个 IP 库一致：${item.region}`}>
              <CheckCircleFilled style={{ color: 'var(--teal)' }} aria-label="两库一致" />
            </Tooltip>
          )}
          {item.check === 'conflict' && (
            <Tooltip title={`两个 IP 库不一致：主库为${item.region}，第二库为${item.alt_region}。归属存疑`}>
              <span className="ip-check-conflict"><WarningFilled /> 另一库：{item.alt_region}</span>
            </Tooltip>
          )}
          {item.check === 'unverified' && (
            <Tooltip title={item.alt_region ? `第二库给出的是${item.alt_region}，这是它定位不了时的默认值，不能作为依据` : '第二个 IP 库对这个地址没有省份结论'}>
              <QuestionCircleOutlined style={{ color: 'var(--muted)' }} aria-label="第二库无结论" />
            </Tooltip>
          )}
        </Space>
      ),
    },
    { title: '运营商', dataIndex: 'isp', key: 'isp', render: (v: string) => v || '-' },
    {
      title: '请求数',
      dataIndex: 'requests',
      key: 'requests',
      render: (v: number) => `${formatNumber(v)}（${percent(v, user.requests)}）`,
    },
    { title: '首次出现 (UTC+8)', dataIndex: 'first_seen', key: 'first_seen' },
    { title: '最近出现 (UTC+8)', dataIndex: 'last_seen', key: 'last_seen' },
  ];

  const renderIps = (user: UserIpSummary) => (
    <div className="user-ip-detail">
      <Table dataSource={user.ips} columns={ipColumns(user)} rowKey="ip" size="small" pagination={false} />
      {user.ip_count > user.ips.length && (
        <div className="user-ip-note">共 {formatNumber(user.ip_count)} 个 IP，这里只列出请求最多的前 {user.ips.length} 个。</div>
      )}
    </div>
  );

  const db = result?.ip_database;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 12 }}>
        <div>
          <Title level={4} style={{ margin: 0 }}>
            <EnvironmentOutlined style={{ color: 'var(--primary)', marginRight: 8 }} />
            用户 IP 归属
          </Title>
          <div style={{ color: 'var(--muted)', fontSize: 13, marginTop: 2 }}>
            用离线 IP 归属地库识别每个用户用过的客户端 IP；IP 落在两个及以上境内省份的用户标记为「跨省」，境外及港澳台 IP 只展示、不参与判定
          </div>
        </div>
        <Space wrap align="center">
          <TimeRangeSelector value={timeRange} onChange={withReset(setTimeRange)} />
          <Button icon={<ReloadOutlined />} onClick={loadData} loading={loading}>刷新</Button>
        </Space>
      </div>

      {result?.truncated && (
        <Alert type="warning" showIcon message="该时间范围内的用户与 IP 组合过多，只统计了其中一部分，请缩短时间范围。" />
      )}
      {!!result?.unlocated_ipv6 && db && !db.v6 && (
        <Alert
          type="info"
          showIcon
          message={`有 ${formatNumber(result.unlocated_ipv6)} 个 IPv6 地址未能识别归属`}
          description="尚未加载 IPv6 归属地库，这些地址不参与跨省判定。把 ip2region_v6.xdb 放到面板的 data 目录后重启即可启用。"
        />
      )}

      <Card bordered={false}>
        <div className="user-ip-toolbar">
          <Space size={32} wrap>
            <Statistic title="活跃用户" value={result?.total_users ?? 0} />
            <Statistic
              title="跨省用户"
              value={result?.cross_users ?? 0}
              suffix={<span className="user-ip-share">{percent(result?.cross_users ?? 0, result?.total_users ?? 0)}</span>}
            />
            {hasAlt && (
              <>
                <Statistic title="其中两库确认" value={result?.cross_confirmed_users ?? 0} />
                <Tooltip title={`第二个 IP 库有省份结论的 ${formatNumber(result?.compared_ips)} 条 IP 记录中，${formatNumber(result?.agreed_ips)} 条与主库一致`}>
                  <Statistic title="两库省份一致率" value={percent(result?.agreed_ips ?? 0, result?.compared_ips ?? 0)} />
                </Tooltip>
              </>
            )}
          </Space>
          <Space wrap align="center">
            <Select
              value={scope}
              onChange={withReset(setScope)}
              aria-label="用户范围"
              style={{ width: 190 }}
              options={[
                { value: 'all', label: '全部用户' },
                { value: 'cross', label: '跨省用户' },
                { value: 'confirmed', label: '两库确认的跨省用户', disabled: !hasAlt },
              ]}
            />
            <Select
              allowClear
              showSearch
              placeholder="按省份筛选"
              value={region}
              onChange={withReset(setRegion)}
              options={(result?.regions || []).map((r) => ({ value: r, label: r }))}
              style={{ width: 150 }}
            />
            <Input.Search
              allowClear
              placeholder="查找 UID"
              inputMode="numeric"
              onSearch={(value) => withReset(setUid)(value.trim().replace(/\D/g, ''))}
              style={{ width: 170 }}
            />
            <Select value={sortBy} onChange={withReset(setSortBy)} options={SORT_OPTIONS} style={{ width: 160 }} />
          </Space>
        </div>

        <Table
          dataSource={result?.data || []}
          columns={columns}
          rowKey="user_id"
          loading={loading}
          expandable={{ expandedRowRender: renderIps, expandRowByClick: false }}
          pagination={{
            current: page,
            pageSize,
            total: result?.total ?? 0,
            showSizeChanger: true,
            pageSizeOptions: ['20', '50', '100', '200'],
            showTotal: (total) => `共 ${formatNumber(total)} 个用户`,
            onChange: (nextPage, nextSize) => {
              setPage(nextSize !== pageSize ? 1 : nextPage);
              setPageSize(nextSize);
            },
          }}
          scroll={{ x: 760 }}
        />

        {db && (
          <div className="user-ip-note">
            归属地库：ip2region（离线查询，IP 不会发往外部）。IPv4 {db.v4 ? `已加载（${db.v4_source}）` : '未加载'}，IPv6{' '}
            {db.v6 ? `已加载（${db.v6_source}）` : '未加载'}。
            {db.alt
              ? `省份交叉比对库：${db.alt_name}（${db.alt_built || '日期未知'} 版）。两库一致标绿色对勾，不一致标“另一库”，只按主库判断而未获确认的跨省显示为“待确认”。`
              : '未加载第二个 IP 库，跨省只依据 ip2region 判断；在服务器上运行 access-log ipdb 可下载用于交叉比对的库。'}
            {db.alt && db.alt_name.toUpperCase().startsWith('DBIP') && (
              <>
                <a href="https://db-ip.com" target="_blank" rel="noreferrer">IP Geolocation by DB-IP</a>。
              </>
            )}
            归属地是 IP 的注册位置，手机流量和运营商 NAT 的 IP 可能与用户实际所在省份不符。
          </div>
        )}
      </Card>
    </div>
  );
};
