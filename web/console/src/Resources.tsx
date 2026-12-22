import { useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  DatePicker,
  Descriptions,
  Drawer,
  Empty,
  Input,
  Progress,
  Select,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import type { TableColumnsType } from 'antd'
import {
  ArrowRightOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  PlusOutlined,
  SyncOutlined,
} from '@ant-design/icons'
import { date, labels, options, pretty, useConsole, useQuery, type Action, type Row } from './api'

function useJobRefresh(active: boolean) {
  const { refresh, revision } = useConsole()
  useEffect(() => {
    if (!active) return
    const timer = window.setTimeout(() => {
      if (!document.hidden) refresh()
    }, 5000)
    const resume = () => {
      if (!document.hidden) refresh()
    }
    document.addEventListener('visibilitychange', resume)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', resume)
    }
  }, [active, revision])
}

function Status({ value }: { value: string }) {
  const color = ['Success', 'Active', 'Normal'].includes(value)
    ? 'success'
    : ['Fail', 'Failed'].includes(value)
      ? 'error'
      : ['Pending', 'Submitted', 'Paused'].includes(value)
        ? 'warning'
        : ['Transcoding', 'Running'].includes(value)
          ? 'processing'
          : 'default'
  return (
    <Tag color={color} variant="filled">
      {labels[value] || value || '—'}
    </Tag>
  )
}

export function Details({ title, row, close }: { title: string; row: Row; close: () => void }) {
  const { call } = useConsole()
  const isJob = !!row.JobType && !!row.JobId
  const { data, error, loading } = useQuery(async (): Promise<Row> =>
    isJob
      ? (
          await call('QueryJob', {
            JobId: row.JobId,
            IncludeFfmpegLog: true,
            ...(row.owner ? { UserId: row.owner } : {}),
          })
        ).Job
      : row,
  )
  const { FfmpegLog, ...record } = data ?? {}
  return (
    <Drawer title={title} size={640} open onClose={close}>
      {error && <Alert type="error" title={error} />}
      <Spin spinning={loading && !data}>
        {isJob && data && (
          <>
            <Descriptions
              column={1}
              items={[
                {
                  key: 'job',
                  label: '任务 ID',
                  children: <Typography.Text copyable>{data.JobId}</Typography.Text>,
                },
                { key: 'state', label: '状态', children: <Status value={data.State} /> },
                { key: 'src', label: '输入文件', children: data.Input.Bucket + '/' + data.Input.Object },
                { key: 'time', label: '创建时间', children: date(data.CreateTime) },
              ]}
            />
            {data.Message && <Alert type="warning" title={data.Message} />}
            {!!data.Outputs?.length && (
              <>
                <h3>输出文件</h3>
                {data.Outputs.map((out: Row, i: number) => (
                  <div key={i}>
                    <Status value={out.State} />
                    {out.OutputObject}
                    <Progress
                      percent={out.Percent || 0}
                      status={out.State === 'Fail' ? 'exception' : undefined}
                    />
                  </div>
                ))}
              </>
            )}
            <h3>FFmpeg 日志</h3>
            <pre>{FfmpegLog || '暂无日志'}</pre>
          </>
        )}
        {row.AccessKey?.AccessKeySecret ? (
          <>
            <Alert type="warning" title="关闭后将无法再次查看 Secret，请妥善保存。" />
            {row.ProvisioningWarning && <Alert type="warning" title={row.ProvisioningWarning} />}
            {row.User && (
              <h3>
                {row.User.UserName} · {row.User.UserId}
              </h3>
            )}
            <h3>AccessKey ID</h3>
            <Typography.Text copyable>{row.AccessKey.AccessKeyId}</Typography.Text>
            <h3>AccessKey Secret</h3>
            <Typography.Text copyable>{row.AccessKey.AccessKeySecret}</Typography.Text>
          </>
        ) : (
          <>
            <h3>资源数据</h3>
            <pre>{pretty(error ? row : record)}</pre>
          </>
        )}
      </Spin>
    </Drawer>
  )
}

const jobTypes = ['Transcode', 'Snapshot', 'MediaInfo', 'Analysis']
const states = ['Submitted', 'Transcoding', 'Success', 'Fail', 'Canceled']
const jobFields = ['JobId', 'JobType', 'Input', 'State', 'Percent', 'CreateTime']
type ResourceDef = {
  action: Action
  list: string
  id: string
  fields: string[]
  create?: [Action, string]
  edit?: Action
  remove?: Action
  local?: boolean
}
const defs: Record<string, ResourceDef> = {
  endpoints: {
    action: 'ListStorageEndpoints',
    list: 'Endpoints',
    id: 'Endpoint',
    fields: ['Endpoint', 'Region', 'PathStyle', 'UseSSL'],
    local: true,
  },
  jobs: {
    action: 'ListJobs',
    list: 'JobList',
    id: 'JobId',
    fields: jobFields,
    create: ['SubmitJobs', '提交任务'],
  },
  all: { action: 'ListAllJobs', list: 'JobList', id: 'JobId', fields: ['UserId', ...jobFields] },
  pipes: {
    action: 'ListPipeline',
    list: 'PipelineList',
    id: 'PipelineId',
    fields: ['Name', 'PipelineId', 'State', 'MaxConcurrency', 'CapabilityClass', 'NotifyConfig'],
    create: ['AddPipeline', '新建管道'],
    edit: 'UpdatePipeline',
    remove: 'DeletePipeline',
  },
  transcode: {
    action: 'ListTranscodeTemplate',
    list: 'TranscodeTemplateList',
    id: 'TranscodeTemplateId',
    fields: ['Name', 'TranscodeTemplateId', 'Container', 'Video', 'Audio', 'UpdateTime'],
    create: ['AddTranscodeTemplate', '新建转码模板'],
    edit: 'UpdateTranscodeTemplate',
    remove: 'DeleteTranscodeTemplate',
  },
  snapshot: {
    action: 'ListSnapshotTemplate',
    list: 'SnapshotTemplateList',
    id: 'SnapshotTemplateId',
    fields: ['Name', 'SnapshotTemplateId', 'Type', 'Count', 'Format', 'UpdateTime'],
    create: ['AddSnapshotTemplate', '新建截图模板'],
    edit: 'UpdateSnapshotTemplate',
    remove: 'DeleteSnapshotTemplate',
  },
  watermark: {
    action: 'ListWatermarkTemplate',
    list: 'WatermarkTemplateList',
    id: 'WatermarkTemplateId',
    fields: ['Name', 'WatermarkTemplateId', 'Type', 'Content', 'Position', 'UpdateTime'],
    create: ['AddWatermarkTemplate', '新建水印模板'],
    edit: 'UpdateWatermarkTemplate',
    remove: 'DeleteWatermarkTemplate',
  },
  workflows: {
    action: 'ListMediaWorkflow',
    list: 'MediaWorkflowList',
    id: 'MediaWorkflowId',
    fields: ['Name', 'MediaWorkflowId', 'State', 'UpdateTime'],
    create: ['AddMediaWorkflow', '新建工作流'],
    edit: 'UpdateMediaWorkflow',
    remove: 'DeleteMediaWorkflow',
  },
  runs: {
    action: 'ListMediaWorkflowExecution',
    list: 'MediaWorkflowExecutionList',
    id: 'RunId',
    fields: ['RunId', 'MediaWorkflowId', 'Input', 'State', 'CreateTime', 'FinishTime'],
  },
  buckets: {
    action: 'ListBuckets',
    list: 'BucketList',
    id: 'Bucket',
    fields: ['Bucket', 'Kind', 'Endpoint', 'Region', 'Status', 'LastValidateTime'],
    create: ['RegisterBucket', '登记存储桶'],
    edit: 'UpdateBucketCredentials',
    remove: 'DeleteBucket',
    local: true,
  },
  notices: {
    action: 'ListNotifications',
    list: 'NotificationList',
    id: 'NotificationId',
    fields: ['JobId', 'EventType', 'Url', 'Status', 'Attempts', 'CreateTime'],
  },
  keys: {
    action: 'ListAccessKeys',
    list: 'AccessKeys',
    id: 'AccessKeyId',
    fields: ['AccessKeyId', 'Name', 'Scope', 'Status', 'LastUsedTime', 'CreateTime'],
    create: ['CreateAccessKey', '创建访问密钥'],
    remove: 'DeleteAccessKey',
    local: true,
  },
  audit: {
    action: 'DescribeOperationLogs',
    list: 'OperationLogs',
    id: 'RequestId',
    fields: ['CreateTime', 'Action', 'AccessKeyId', 'ClientIp', 'Status', 'DurationMs'],
  },
  users: {
    action: 'ListUsers',
    list: 'Users',
    id: 'UserId',
    fields: ['UserName', 'UserId', 'Role', 'Status', 'CreateTime'],
    create: ['CreateUser', '创建用户'],
    edit: 'UpdateUser',
    remove: 'DeleteUser',
  },
}
const headings: Record<string, string> = {
  Name: '名称',
  JobId: '任务 ID',
  Input: '输入文件',
  State: '状态',
  Status: '状态',
  JobType: '任务类型',
  Percent: '进度',
  CreateTime: '创建时间',
  UpdateTime: '更新时间',
  FinishTime: '结束时间',
  PipelineId: '管道 ID',
  MaxConcurrency: '并发配额',
  CapabilityClass: '节点类型',
  NotifyConfig: '回调通知',
  Container: '封装格式',
  Video: '视频编码',
  Audio: '音频编码',
  Type: '类型',
  Count: '数量',
  Format: '格式',
  Content: '内容',
  Position: '位置',
  MediaWorkflowId: '工作流 ID',
  RunId: '执行 ID',
  UseSSL: 'HTTPS',
  PathStyle: '路径式寻址',
  Bucket: '存储桶',
  Kind: '来源',
  Endpoint: '存储端点',
  Region: '区域',
  LastValidateTime: '上次校验',
  EventType: '事件',
  Url: '回调地址',
  Attempts: '尝试次数',
  AccessKeyId: 'AccessKey ID',
  Scope: '权限',
  LastUsedTime: '上次使用',
  Action: '操作',
  ClientIp: '来源 IP',
  DurationMs: '耗时 (ms)',
  UserName: '用户名',
  UserId: '用户 ID',
  Role: '角色',
}

function columns(fields: string[], page: string): TableColumnsType<Row> {
  return fields.map((key) => ({
    title: headings[key] || '模板 ID',
    key,
    dataIndex: key,
    ellipsis: true,
    width: key.endsWith('Time')
      ? 178
      : ['Status', 'State', 'Percent', 'JobType'].includes(key)
        ? 100
        : ['JobId', 'Input', 'AccessKeyId', 'Action'].includes(key)
          ? 190
          : undefined,
    render: (v, row) => {
      if (key.endsWith('Time')) return date(v)
      if (key === 'Status' || key === 'State')
        return <Status value={page === 'audit' ? (row.Code ? 'Fail' : 'Success') : v} />
      if (typeof v === 'boolean') return v ? '是' : '否'
      if (key === 'Input') return v?.Object || '—'
      if (key === 'Percent')
        return <Progress percent={v} size="small" status={row.State === 'Fail' ? 'exception' : undefined} />
      if (key === 'MaxConcurrency') return v || '不限'
      if (key === 'NotifyConfig') return v?.URL || '未配置'
      if (key === 'Container') return v?.Format || '—'
      if (key === 'Video' || key === 'Audio') return v?.Codec || '—'
      if (v === null || v === undefined || v === '') return '—'
      return (['Role', 'Scope', 'Kind', 'JobType', 'Type'].includes(key) ? labels[v] : undefined) || v
    },
  }))
}

export function Resource({ page, title }: { page: string; title: string }) {
  const tabs =
    page === 'templates'
      ? [
          ['transcode', '转码模板'],
          ['snapshot', '截图模板'],
          ['watermark', '水印模板'],
        ]
      : page === 'flows'
        ? [
            ['workflows', '工作流列表'],
            ['runs', '执行实例'],
          ]
        : []
  const [active, change] = useState(tabs[0]?.[0] || page)
  const { writable, open } = useConsole()
  const create = defs[active].create
  return (
    <>
      <div className="title">
        <h1>{title}</h1>
        {writable && create && (
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open(...create)}>
            {create[1]}
          </Button>
        )}
      </div>
      <section className="panel">
        {!!tabs.length && (
          <Tabs activeKey={active} onChange={change} items={tabs.map(([key, label]) => ({ key, label }))} />
        )}
        <Listing key={active} page={active} />
      </section>
    </>
  )
}

function Listing({ page }: { page: string }) {
  const { call, session, writable, open, refresh, inspect, selectUser } = useConsole()
  const { modal, message } = App.useApp()
  const def = defs[page]
  const [filters, setFilters] = useState<Row>({})
  const [n, paginate] = useState(1)
  const jobs = page === 'jobs' || page === 'all'
  const params = { ...filters, ...(def.local ? {} : { PageNo: n, PageSize: 10 }) }
  const { data, loading, error } = useQuery(async (): Promise<Row> => {
    const action = filters.Name ? (page === 'pipes' ? 'SearchPipeline' : 'SearchMediaWorkflow') : def.action
    return call(action, params)
  }, pretty(params))
  const filter = (values: Row) => {
    setFilters({ ...filters, ...values })
    paginate(1)
  }
  const search = (key: string, placeholder: string) => (
    <Input.Search
      allowClear
      placeholder={placeholder}
      style={{ width: 220 }}
      onSearch={(v) => filter({ [key]: v.trim() || undefined })}
    />
  )
  const choose = (key: string, placeholder: string, values: string[]) => (
    <Select
      allowClear
      placeholder={placeholder}
      style={{ width: 140 }}
      options={options(values)}
      onChange={(v) => filter({ [key]: v })}
    />
  )
  const operate = (action: Action, values: Row, label: string, name: string) =>
    modal.confirm({
      title: '确认' + label + '？',
      content: action === 'DeleteUser' ? name + ' 的全部访问密钥也将删除。' : name,
      okText: label,
      okButtonProps: { danger: action.startsWith('Delete') },
      onOk: async () => {
        try {
          await call(action, values)
          message.success(label + '成功')
          refresh()
        } catch (e) {
          message.error((e as Error).message)
          throw e
        }
      },
    })
  const ops = (r: Row) => {
    const id = r[def.id],
      active = (r.State || r.Status) === 'Active'
    const target = { [page === 'keys' ? 'TargetAccessKeyId' : def.id]: id }
    const btn = (label: string, action: Action, extra: Row = {}) => (
      <Button
        type="link"
        danger={label === '删除'}
        onClick={() => operate(action, { ...target, ...extra }, label, r.Name || r.UserName || String(id))}
      >
        {label}
      </Button>
    )
    const mutable =
      writable &&
      !(page === 'users' && r.Role === 'service') &&
      !(page === 'keys' && session.AccessKeyId === id) &&
      !(page === 'buckets' && r.Kind === 'platform' && session.Role !== 'root')
    return (
      <Space size={0}>
        <Button
          type="link"
          onClick={() =>
            inspect(jobs ? '任务详情' : '详细信息', page === 'all' ? { ...r, owner: r.UserId } : r)
          }
        >
          详情
        </Button>
        {page === 'users' && active && r.Role === 'user' && (
          <Button type="link" onClick={() => selectUser(r)}>
            管理资源
          </Button>
        )}
        {mutable && (
          <>
            {def.edit && (page !== 'buckets' || r.Kind === 'own') && (
              <Button
                type="link"
                onClick={() => open(def.edit!, page === 'buckets' ? '更新凭证' : '编辑', r)}
              >
                {page === 'buckets' ? '更新凭证' : '编辑'}
              </Button>
            )}
            {page === 'pipes' &&
              btn(active ? '暂停' : '启用', 'UpdatePipeline', { State: active ? 'Paused' : 'Active' })}
            {page === 'jobs' && states.slice(0, 2).includes(r.State) && btn('取消任务', 'CancelJob')}
            {page === 'workflows' && (
              <>
                {active && (
                  <Button type="link" onClick={() => open('SubmitMediaWorkflowJob', '运行工作流', r)}>
                    运行
                  </Button>
                )}
                {btn(active ? '停用' : '启用', active ? 'DeactivateMediaWorkflow' : 'ActivateMediaWorkflow')}
              </>
            )}
            {page === 'buckets' && (
              <>
                {r.Kind === 'own' && btn('校验', 'ValidateBucket')}
                {btn(active ? '停用' : '启用', active ? 'DisableBucket' : 'EnableBucket')}
              </>
            )}
            {page === 'keys' &&
              btn(active ? '禁用' : '启用', 'UpdateAccessKey', { Status: active ? 'Disabled' : 'Active' })}
            {page === 'users' &&
              btn(active ? '禁用' : '启用', 'UpdateUser', { Status: active ? 'Disabled' : 'Active' })}
            {page === 'notices' && r.Status === 'Failed' && btn('重发', 'ResendNotification')}
            {def.remove && btn('删除', def.remove)}
          </>
        )}
      </Space>
    )
  }
  const rows: Row[] = data?.[def.list] || []
  useJobRefresh(jobs && rows.some((r) => states.slice(0, 2).includes(r.State)))
  const total = data?.Total ?? rows.length
  const width = ['users', 'workflows', 'buckets'].includes(page) ? 286 : def.remove ? 210 : jobs ? 160 : 120
  return (
    <>
      {page === 'endpoints' && (
        <Alert
          type="info"
          showIcon
          title="这里显示当前 API 实例的存储端点白名单。请在服务配置的 storage.endpoint_allowlist 中维护。"
        />
      )}
      {page === 'keys' && (
        <Alert type="info" showIcon title="密钥用于调用 OpenAPI 和 SDK。Secret 仅在创建时显示一次。" />
      )}
      <div className="filters">
        {jobs && (
          <>
            {choose('State', '全部状态', states)}
            {choose('JobType', '全部类型', jobTypes)}
            {search('PipelineId', '管道 ID')}
          </>
        )}
        {page === 'audit' && (
          <>
            {search('ActionName', '操作名称')}
            {choose('Status', '全部结果', ['Success', 'Fail'])}
          </>
        )}
        {(jobs || page === 'audit') && (
          <DatePicker.RangePicker
            showTime
            onChange={(range) =>
              filter({ StartTime: range?.[0]?.toISOString(), EndTime: range?.[1]?.toISOString() })
            }
          />
        )}
        {page === 'notices' && (
          <>
            {search('JobId', '任务 ID')}
            {choose('Status', '全部状态', ['Pending', 'Success', 'Failed'])}
          </>
        )}
        {(page === 'pipes' || page === 'workflows') && search('Name', '搜索名称')}
        {page === 'runs' && search('MediaWorkflowId', '工作流 ID')}
        <span>共 {total} 条</span>
      </div>
      {error && (
        <Alert title={error} type="error" showIcon action={<Button onClick={refresh}>重试</Button>} />
      )}
      <Table
        rowKey={def.id}
        loading={loading}
        dataSource={rows}
        scroll={{ x: Math.max(860, def.fields.length * 150 + width) }}
        columns={[
          ...columns(def.fields, page),
          { title: '操作', key: 'ops', fixed: 'end', width, render: (_, r) => ops(r) },
        ]}
        pagination={{
          current: n,
          total,
          pageSize: 10,
          showSizeChanger: false,
          onChange: paginate,
          hideOnSinglePage: true,
        }}
      />
    </>
  )
}

export function Dashboard() {
  const { call, writable, open, inspect, refresh } = useConsole()
  const { data, error, loading } = useQuery(async () => {
    const [jobs, workers, stats] = await Promise.all([
      call('ListJobs', { PageSize: 5 }),
      call('ListWorkers'),
      call('GetJobStatistics', { TimeZone: Intl.DateTimeFormat().resolvedOptions().timeZone }),
    ])
    const counts = states.slice(0, 4).map((state) => stats.States?.[state] || 0)
    const days = (stats.Daily || []).map((d) => ({
      label: d.Date.slice(5).replace('-', '/'),
      value: d.Total,
    }))
    return { jobs, workers: workers.WorkerList || [], counts, days }
  })
  useJobRefresh(!!data && data.counts[0] + data.counts[1] > 0)
  const metrics = [
    { label: '排队中', icon: <ClockCircleOutlined />, color: '#7852df' },
    { label: '处理中', icon: <SyncOutlined />, color: '#3966ff' },
    { label: '已成功', icon: <CheckCircleOutlined />, color: '#09a87a' },
    { label: '已失败', icon: <CloseCircleOutlined />, color: '#f06349' },
  ]
  const [, , done, failed] = data?.counts || [0, 0, 0, 0]
  const max = Math.max(4, ...(data?.days || []).map((day) => day.value))
  const step = Math.ceil(max / 4)
  return (
    <>
      <div className="title">
        <h1>媒体处理概览</h1>
        {writable && (
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open('SubmitJobs', '提交任务')}>
            提交任务
          </Button>
        )}
      </div>
      {error && <Alert type="error" title={error} action={<Button onClick={refresh}>重试</Button>} />}
      <Spin spinning={loading && !data}>
        <div className="metrics">
          {metrics.map(({ label, icon, color }, i) => (
            <section className="panel metric" key={label}>
              <div className="metric-icon" style={{ color, background: color + '12' }}>
                {icon}
              </div>
              <div>
                {label}
                <strong>{data?.counts[i]?.toLocaleString() ?? '—'}</strong>
              </div>
            </section>
          ))}
        </div>
        <div className="charts">
          <section className="panel">
            <div className="panel-head">
              <h2>任务提交趋势</h2>
              <span>近 7 天</span>
            </div>
            <div className="plot">
              {[4, 3, 2, 1, 0].map((tick) => (
                <div key={tick}>
                  <span>{tick * step}</span>
                </div>
              ))}
              <div className="bars">
                {data?.days.map((day) => (
                  <Tooltip key={day.label} title={day.label + ' · ' + day.value + ' 个任务'}>
                    <div>
                      <b style={{ height: (day.value / step) * 25 + '%' }} />
                      <span>{day.label}</span>
                    </div>
                  </Tooltip>
                ))}
              </div>
            </div>
          </section>
          <section className="panel">
            <div className="panel-head">
              <h2>计算节点</h2>
              <span>{data?.workers.length ?? '—'} 个在线</span>
            </div>
            <div className="workers">
              {data?.workers.length ? (
                data.workers.map((w) => (
                  <div key={w.WorkerId}>
                    <div className="panel-head">
                      <Typography.Text ellipsis={{ tooltip: w.WorkerId }}>{w.WorkerId}</Typography.Text>
                      <Status value={w.Status} />
                    </div>
                    <Progress
                      percent={Math.round((100 * w.Running) / (w.Concurrency || 1))}
                      showInfo={false}
                      size="small"
                    />
                    <div className="panel-head">
                      <span>
                        {w.CapabilityClass} {w.GpuSpec}
                      </span>
                      <span>
                        负载 {w.Running} / {w.Concurrency}
                      </span>
                    </div>
                  </div>
                ))
              ) : (
                <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无在线节点" />
              )}
            </div>
            <div className="panel-head rate">
              <span>任务成功率</span>
              <strong>{done + failed ? ((100 * done) / (done + failed)).toFixed(1) + '%' : '—'}</strong>
            </div>
          </section>
        </div>
        <section className="panel">
          <div className="panel-head">
            <h2>最近任务</h2>
            <Button type="link" href="#jobs">
              全部任务 <ArrowRightOutlined />
            </Button>
          </div>
          <Table<Row>
            pagination={false}
            rowKey="JobId"
            dataSource={data?.jobs.JobList?.filter((j) => j !== null) || []}
            scroll={{ x: 950 }}
            columns={[
              ...columns(jobFields, 'jobs'),
              {
                title: '操作',
                width: 80,
                render: (_, r) => (
                  <Button type="link" onClick={() => inspect('任务详情', r)}>
                    详情
                  </Button>
                ),
              },
            ]}
            locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无任务" /> }}
          />
        </section>
      </Spin>
    </>
  )
}
