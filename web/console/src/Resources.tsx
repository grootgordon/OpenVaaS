import { useLocale, type TextKey } from './i18n'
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
import { pretty, useConsole, useQuery, type Action, type Row } from './api'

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
  const { label } = useLocale()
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
      {label(value) || '—'}
    </Tag>
  )
}

export function Details({ title, row, close }: { title: string; row: Row; close: () => void }) {
  const { t, date } = useLocale()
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
                  label: t.mpsJobId,
                  children: <Typography.Text copyable>{data.JobId}</Typography.Text>,
                },
                { key: 'state', label: t.status, children: <Status value={data.State} /> },
                { key: 'src', label: t.inputFile, children: data.Input.Bucket + '/' + data.Input.Object },
                { key: 'time', label: t.created, children: date(data.CreateTime) },
              ]}
            />
            {data.Message && <Alert type="warning" title={data.Message} />}
            {!!data.Outputs?.length && (
              <>
                <h3>{t.outputFiles}</h3>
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
            <h3>{t.ffmpegLogs}</h3>
            <pre>{FfmpegLog || t.noLogs}</pre>
          </>
        )}
        {row.AccessKey?.AccessKeySecret ? (
          <>
            <Alert type="warning" title={t.saveSecret} />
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
            <h3>{t.resourceData}</h3>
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
  create?: [Action, TextKey]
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
    create: ['SubmitJobs', 'submitJob'],
  },
  all: { action: 'ListAllJobs', list: 'JobList', id: 'JobId', fields: ['UserId', ...jobFields] },
  pipes: {
    action: 'ListPipeline',
    list: 'PipelineList',
    id: 'PipelineId',
    fields: ['Name', 'PipelineId', 'State', 'MaxConcurrency', 'CapabilityClass', 'NotifyConfig'],
    create: ['AddPipeline', 'newPipeline'],
    edit: 'UpdatePipeline',
    remove: 'DeletePipeline',
  },
  transcode: {
    action: 'ListTranscodeTemplate',
    list: 'TranscodeTemplateList',
    id: 'TranscodeTemplateId',
    fields: ['Name', 'TranscodeTemplateId', 'Container', 'Video', 'Audio', 'UpdateTime'],
    create: ['AddTranscodeTemplate', 'newTranscode'],
    edit: 'UpdateTranscodeTemplate',
    remove: 'DeleteTranscodeTemplate',
  },
  snapshot: {
    action: 'ListSnapshotTemplate',
    list: 'SnapshotTemplateList',
    id: 'SnapshotTemplateId',
    fields: ['Name', 'SnapshotTemplateId', 'Type', 'Count', 'Format', 'UpdateTime'],
    create: ['AddSnapshotTemplate', 'newSnapshot'],
    edit: 'UpdateSnapshotTemplate',
    remove: 'DeleteSnapshotTemplate',
  },
  watermark: {
    action: 'ListWatermarkTemplate',
    list: 'WatermarkTemplateList',
    id: 'WatermarkTemplateId',
    fields: ['Name', 'WatermarkTemplateId', 'Type', 'Content', 'Position', 'UpdateTime'],
    create: ['AddWatermarkTemplate', 'newWatermark'],
    edit: 'UpdateWatermarkTemplate',
    remove: 'DeleteWatermarkTemplate',
  },
  workflows: {
    action: 'ListMediaWorkflow',
    list: 'MediaWorkflowList',
    id: 'MediaWorkflowId',
    fields: ['Name', 'MediaWorkflowId', 'State', 'UpdateTime'],
    create: ['AddMediaWorkflow', 'newWorkflow'],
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
    create: ['RegisterBucket', 'registerBucket'],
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
    create: ['CreateAccessKey', 'newKey'],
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
    create: ['CreateUser', 'newUser'],
    edit: 'UpdateUser',
    remove: 'DeleteUser',
  },
}
function columns(
  { t, date, label }: ReturnType<typeof useLocale>,
  fields: string[],
  page: string,
): TableColumnsType<Row> {
  const headings: Record<string, string> = {
    Name: t.name,
    JobId: t.mpsJobId,
    Input: t.inputFile,
    State: t.status,
    Status: t.status,
    JobType: t.jobType,
    Percent: t.progress,
    CreateTime: t.created,
    UpdateTime: t.updated,
    FinishTime: t.finished,
    PipelineId: t.pipelineId,
    MaxConcurrency: t.concurrency,
    CapabilityClass: t.workerType,
    NotifyConfig: t.callback,
    Container: t.container,
    Video: t.videoCodec,
    Audio: t.audioCodec,
    Type: t.type,
    Count: t.count,
    Format: t.format,
    Content: t.content,
    Position: t.position,
    MediaWorkflowId: t.workflowId,
    RunId: t.runId,
    UseSSL: 'HTTPS',
    PathStyle: t.pathStyle,
    Bucket: t.bucket,
    Kind: t.source,
    Endpoint: t.endpoint,
    Region: t.region,
    LastValidateTime: t.validated,
    EventType: t.event,
    Url: t.callbackUrl,
    Attempts: t.attempts,
    AccessKeyId: 'AccessKey ID',
    Scope: t.permissions,
    LastUsedTime: t.lastUsed,
    Action: t.action,
    ClientIp: t.clientIp,
    DurationMs: t.elapsed,
    UserName: t.userName,
    UserId: t.userId,
    Role: t.role,
  }

  return fields.map((key) => ({
    title: headings[key] || t.templateId,
    key,
    dataIndex: key,
    ellipsis: true,
    width: key.endsWith('Time')
      ? 190
      : ['Status', 'State', 'Percent', 'JobType'].includes(key)
        ? 128
        : ['JobId', 'Input', 'AccessKeyId', 'Action'].includes(key)
          ? 190
          : undefined,
    render: (v, row) => {
      if (key.endsWith('Time')) return date(v)
      if (key === 'Status' || key === 'State')
        return <Status value={page === 'audit' ? (row.Code ? 'Fail' : 'Success') : v} />
      if (typeof v === 'boolean') return v ? t.yes : t.no
      if (key === 'Input') return v?.Object || '—'
      if (key === 'Percent')
        return <Progress percent={v} size="small" status={row.State === 'Fail' ? 'exception' : undefined} />
      if (key === 'MaxConcurrency') return v || t.unlimited
      if (key === 'NotifyConfig') return v?.URL || t.notConfigured
      if (key === 'Container') return v?.Format || '—'
      if (key === 'Video' || key === 'Audio') return v?.Codec || '—'
      if (v === null || v === undefined || v === '') return '—'
      return (
        (['Role', 'Scope', 'Kind', 'JobType', 'Type', 'EventType'].includes(key) ? label(v) : undefined) || v
      )
    },
  }))
}

export function Resource({ page, title }: { page: string; title: string }) {
  const { t } = useLocale()
  const tabs =
    page === 'templates'
      ? [
          ['transcode', t.transcodeTemplates],
          ['snapshot', t.snapshotTemplates],
          ['watermark', t.watermarkTemplates],
        ]
      : page === 'flows'
        ? [
            ['workflows', t.workflowList],
            ['runs', t.runs],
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
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open(create[0], t[create[1]])}>
            {t[create[1]]}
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
  const i18n = useLocale()
  const { t, options } = i18n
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
      style={{ width: 160 }}
      options={options(values)}
      onChange={(v) => filter({ [key]: v })}
    />
  )
  const operate = (action: Action, values: Row, label: string, name: string) =>
    modal.confirm({
      title: t.confirm(label),
      content: action === 'DeleteUser' ? t.deleteKeys(name) : name,
      okText: label,
      okButtonProps: { danger: action.startsWith('Delete') },
      onOk: async () => {
        try {
          await call(action, values)
          message.success(t.success(label))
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
        danger={action.startsWith('Delete')}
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
      <Space wrap size={0}>
        <Button
          type="link"
          onClick={() =>
            inspect(jobs ? t.jobDetails : t.detailTitle, page === 'all' ? { ...r, owner: r.UserId } : r)
          }
        >
          {t.details}
        </Button>
        {page === 'users' && active && r.Role === 'user' && (
          <Button type="link" onClick={() => selectUser(r)}>
            {t.manageResources}
          </Button>
        )}
        {mutable && (
          <>
            {def.edit && (page !== 'buckets' || r.Kind === 'own') && (
              <Button
                type="link"
                onClick={() => open(def.edit!, page === 'buckets' ? t.credentials : t.edit, r)}
              >
                {page === 'buckets' ? t.credentials : t.edit}
              </Button>
            )}
            {page === 'pipes' &&
              btn(active ? t.pause : t.enable, 'UpdatePipeline', { State: active ? 'Paused' : 'Active' })}
            {page === 'jobs' && states.slice(0, 2).includes(r.State) && btn(t.cancelJob, 'CancelJob')}
            {page === 'workflows' && (
              <>
                {active && (
                  <Button type="link" onClick={() => open('SubmitMediaWorkflowJob', t.runWorkflow, r)}>
                    {t.run}
                  </Button>
                )}
                {btn(
                  active ? t.deactivate : t.enable,
                  active ? 'DeactivateMediaWorkflow' : 'ActivateMediaWorkflow',
                )}
              </>
            )}
            {page === 'buckets' && (
              <>
                {r.Kind === 'own' && btn(t.validate, 'ValidateBucket')}
                {btn(active ? t.deactivate : t.enable, active ? 'DisableBucket' : 'EnableBucket')}
              </>
            )}
            {page === 'keys' &&
              btn(active ? t.disable : t.enable, 'UpdateAccessKey', {
                Status: active ? 'Disabled' : 'Active',
              })}
            {page === 'users' &&
              btn(active ? t.disable : t.enable, 'UpdateUser', { Status: active ? 'Disabled' : 'Active' })}
            {page === 'notices' && r.Status === 'Failed' && btn(t.resend, 'ResendNotification')}
            {def.remove && btn(t.remove, def.remove)}
          </>
        )}
      </Space>
    )
  }
  const rows: Row[] = data?.[def.list] || []
  useJobRefresh(jobs && rows.some((r) => states.slice(0, 2).includes(r.State)))
  const total = data?.Total ?? rows.length
  const width = ['users', 'buckets'].includes(page)
    ? 380
    : page === 'workflows'
      ? 290
      : def.remove
        ? 240
        : jobs || page === 'notices'
          ? 180
          : 120
  return (
    <>
      {page === 'endpoints' && <Alert type="info" showIcon title={t.endpointTip} />}
      {page === 'keys' && <Alert type="info" showIcon title={t.keyTip} />}
      <div className="filters">
        {jobs && (
          <>
            {choose('State', t.allStatuses, states)}
            {choose('JobType', t.allTypes, jobTypes)}
            {search('PipelineId', t.pipelineId)}
          </>
        )}
        {page === 'audit' && (
          <>
            {search('ActionName', t.actionName)}
            {choose('Status', t.allResults, ['Success', 'Fail'])}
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
            {search('JobId', t.mpsJobId)}
            {choose('Status', t.allStatuses, ['Pending', 'Success', 'Failed'])}
          </>
        )}
        {(page === 'pipes' || page === 'workflows') && search('Name', t.searchName)}
        {page === 'runs' && search('MediaWorkflowId', t.workflowId)}
        <span>{t.total(total)}</span>
      </div>
      {error && (
        <Alert title={error} type="error" showIcon action={<Button onClick={refresh}>{t.retry}</Button>} />
      )}
      <Table
        rowKey={def.id}
        loading={loading}
        dataSource={rows}
        scroll={{ x: Math.max(860, def.fields.length * 165 + width) }}
        columns={[
          ...columns(i18n, def.fields, page),
          { title: t.actions, key: 'ops', fixed: 'end', width, render: (_, r) => ops(r) },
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
  const i18n = useLocale()
  const { t, locale } = i18n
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
    { label: t.queued, icon: <ClockCircleOutlined />, color: '#7852df' },
    { label: t.processing, icon: <SyncOutlined />, color: '#3966ff' },
    { label: t.succeeded, icon: <CheckCircleOutlined />, color: '#09a87a' },
    { label: t.failed, icon: <CloseCircleOutlined />, color: '#f06349' },
  ]
  const [, , done, failed] = data?.counts || [0, 0, 0, 0]
  const max = Math.max(4, ...(data?.days || []).map((day) => day.value))
  const step = Math.ceil(max / 4)
  return (
    <>
      <div className="title">
        <h1>{t.mpsOverview}</h1>
        {writable && (
          <Button type="primary" icon={<PlusOutlined />} onClick={() => open('SubmitJobs', t.submitJob)}>
            {t.submitJob}
          </Button>
        )}
      </div>
      {error && <Alert type="error" title={error} action={<Button onClick={refresh}>{t.retry}</Button>} />}
      <Spin spinning={loading && !data}>
        <div className="metrics">
          {metrics.map(({ label, icon, color }, i) => (
            <section className="panel metric" key={label}>
              <div className="metric-icon" style={{ color, background: color + '12' }}>
                {icon}
              </div>
              <div>
                {label}
                <strong>{data?.counts[i]?.toLocaleString(locale) ?? '—'}</strong>
              </div>
            </section>
          ))}
        </div>
        <div className="charts">
          <section className="panel">
            <div className="panel-head">
              <h2>{t.jobTrend}</h2>
              <span>{t.lastWeek}</span>
            </div>
            <div className="plot">
              {[4, 3, 2, 1, 0].map((tick) => (
                <div key={tick}>
                  <span>{tick * step}</span>
                </div>
              ))}
              <div className="bars">
                {data?.days.map((day) => (
                  <Tooltip key={day.label} title={day.label + ' · ' + t.jobCount(day.value)}>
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
              <h2>{t.workers}</h2>
              <span>{t.online(data?.workers.length ?? '—')}</span>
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
                      <span>{t.load(w.Running, w.Concurrency)}</span>
                    </div>
                  </div>
                ))
              ) : (
                <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t.noWorkers} />
              )}
            </div>
            <div className="panel-head rate">
              <span>{t.successRate}</span>
              <strong>{done + failed ? ((100 * done) / (done + failed)).toFixed(1) + '%' : '—'}</strong>
            </div>
          </section>
        </div>
        <section className="panel">
          <div className="panel-head">
            <h2>{t.recentJobs}</h2>
            <Button type="link" href="#jobs">
              {t.allJobs} <ArrowRightOutlined />
            </Button>
          </div>
          <Table<Row>
            pagination={false}
            rowKey="JobId"
            dataSource={data?.jobs.JobList?.filter((j) => j !== null) || []}
            scroll={{ x: 950 }}
            columns={[
              ...columns(i18n, jobFields, 'jobs'),
              {
                title: t.actions,
                width: 100,
                render: (_, r) => (
                  <Button type="link" onClick={() => inspect(t.jobDetails, r)}>
                    {t.details}
                  </Button>
                ),
              },
            ]}
            locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t.noJobs} /> }}
          />
        </section>
      </Spin>
    </>
  )
}
