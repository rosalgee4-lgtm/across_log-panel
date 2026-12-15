import React from 'react';
import { Tag, Tooltip, message } from 'antd';
import { useNavigate } from 'react-router-dom';
import { CopyOutlined } from '@ant-design/icons';
import { isIpLiteral, useIpInfo } from '../../utils/ipInfo.ts';

interface HostTagProps {
  host: string;
}

export const HostTag: React.FC<HostTagProps> = ({ host }) => {
  const navigate = useNavigate();
  // A host that is a bare IP says nothing by itself: show whose network it is.
  const isIp = isIpLiteral(host);
  const info = useIpInfo(isIp ? host : undefined);
  const located = info && info.kind !== 'unknown';
  // The owner can be known (from the AS table) even when the location is not.
  const noted = info && (located || !!info.owner);

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation();
    navigator.clipboard.writeText(host);
    message.success(`已复制域名: ${host}`);
  };

  const tag = (
    <Tag
      className={`entity-tag entity-host${isIp ? ' entity-host-ip' : ''}`}
      onClick={() => navigate(`/hosts/${encodeURIComponent(host)}`)}
    >
      <Tooltip title="点击查看 Host 画像">
        <span>{host}</span>
      </Tooltip>
      <CopyOutlined className="entity-copy" onClick={handleCopy} />
    </Tag>
  );
  if (!noted) return tag;

  const note = (
    <span className="host-ip-note">
      {info.owner &&
        (info.cloud ? (
          <Tag bordered={false} color="gold">{info.owner}</Tag>
        ) : (
          <span>{info.owner}{located ? ' · ' : ''}</span>
        ))}
      {located && info.location}
    </span>
  );
  return (
    <span className="entity-host-wrap">
      {tag}
      {info.asn ? <Tooltip title={`AS${info.asn} ${info.as_name}`}>{note}</Tooltip> : note}
    </span>
  );
};

interface UserTagProps {
  uid: number | string;
}

export const UserTag: React.FC<UserTagProps> = ({ uid }) => {
  const navigate = useNavigate();

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation();
    navigator.clipboard.writeText(String(uid));
    message.success(`已复制 UID: ${uid}`);
  };

  return (
    <Tag color="blue" className="entity-tag entity-uid" onClick={() => navigate(`/users/${uid}`)}>
      <Tooltip title="点击查看用户画像">
        <span>UID: {uid}</span>
      </Tooltip>
      <CopyOutlined className="entity-copy" onClick={handleCopy} />
    </Tag>
  );
};

interface IPTagProps {
  ip: string;
}

export const IPTag: React.FC<IPTagProps> = ({ ip }) => {
  const navigate = useNavigate();

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation();
    navigator.clipboard.writeText(ip);
    message.success(`已复制 IP: ${ip}`);
  };

  return (
    <Tag color="cyan" className="entity-tag entity-ip" onClick={() => navigate(`/ips/${encodeURIComponent(ip)}`)}>
      <Tooltip title="点击查看 IP 分析">
        <span>{ip}</span>
      </Tooltip>
      <CopyOutlined className="entity-copy" onClick={handleCopy} />
    </Tag>
  );
};

interface NodeTagProps {
  nodeId: number;
}

export const NodeTag: React.FC<NodeTagProps> = ({ nodeId }) => {
  const navigate = useNavigate();

  return (
    <Tag
      color="orange"
      style={{ cursor: 'pointer', margin: '2px 0' }}
      onClick={() => navigate(`/nodes/${nodeId}`)}
    >
      <Tooltip title="点击查看节点分析">
        <span>节点 #{nodeId}</span>
      </Tooltip>
    </Tag>
  );
};
