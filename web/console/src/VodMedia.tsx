import { useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Dropdown,
  Empty,
  Input,
  Pagination,
  Segmented,
  Select,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  AppstoreOutlined,
  CameraOutlined,
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  EllipsisOutlined,
  LinkOutlined,
  PlayCircleFilled,
  ProfileOutlined,
  VideoCameraOutlined,
} from '@ant-design/icons'
import { date, labels, options, useConsole, useQuery, type Row } from './api'
import type { Category, VideoDTO } from '../../../sdk/typescript/src/vod-types.ts'

export function size(bytes = 0) {
  if (!bytes) return '0 B'
  const power = Math.min(4, Math.floor(Math.log(bytes) / Math.log(1024)))
  return (
    (bytes / 1024 ** power).toLocaleString('en-US', { maximumFractionDigits: 1 }) +
    ' ' +
    ['B', 'KB', 'MB', 'GB', 'TB'][power]
  )
}
export function duration(value: string | number = 0) {
  const n = Math.round(Number(value))
  if (!n) return Number(value) > 0 ? '00:01' : '—'
  return [Math.floor(n / 3600) || null, Math.floor(n / 60) % 60, n % 60]
    .filter((x) => x !== null)
    .map((x) => String(x).padStart(2, '0'))
    .join(':')
}
export function State({ value }: { value: string }) {
  const color = ['Normal', 'enabled', 'success', 'Success'].includes(value)
    ? 'success'
    : ['fail', 'Blocked', 'Failed', 'failed'].includes(value)
      ? 'error'
      : ['Transcoding', 'submitted', 'processing', 'Pending', 'pending'].includes(value)
        ? 'processing'
        : 'default'
  return (
    <Tag color={color} variant="filled">
      {labels[value] || value}
    </Tag>
  )
}
export function useAutoRefresh(active: boolean) {
  const { revision, refresh } = useConsole()
  useEffect(() => {
    if (!active) return
    const id = setInterval(() => {
      if (!document.hidden) refresh()
    }, 5000)
    return () => clearInterval(id)
  }, [active, revision])
}
function Poster({ video }: { video: VideoDTO }) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [video.CoverURL])
  return (
    <div className={'vod-poster hue-' + (parseInt(video.VideoId.slice(-2), 16) % 5)}>
      {video.CoverURL && !failed ? (
        <img alt="" referrerPolicy="no-referrer" src={video.CoverURL} onError={() => setFailed(true)} />
      ) : (
        <VideoCameraOutlined />
      )}
      <PlayCircleFilled className="vod-play-icon" />
      <span className="vod-time">{duration(video.Duration)}</span>
    </div>
  )
}

function Preview({ id }: { id: string }) {
  const { call } = useConsole()
  const [domain, setDomain] = useState<string>()
  const { data: domains } = useQuery(() => call('ListVodDomain', { DomainStatus: 'enabled', PageSize: 100 }))
  const [state, set] = useState<{ auth?: string; error?: string; items?: Row[] }>({})
  useEffect(() => {
    let active = true
    set({})
    const params = { VideoId: id, PlayDomain: domain }
    Promise.all([call('GetVideoPlayAuth', params), call('GetPlayInfo', params)])
      .then(([auth, play]) => {
        if (active) set({ auth: auth.PlayAuth, items: play.PlayInfoList })
      })
      .catch((e) => {
        if (active) set({ error: e.message })
      })
    return () => {
      active = false
    }
  }, [call, id, domain])
  return (
    <>
      <div className="panel-head">
        <h2>播放预览</h2>
        <Select
          allowClear
          placeholder="默认播放域名"
          style={{ width: '60%' }}
          value={domain}
          onChange={setDomain}
          options={domains?.DomainList?.map((d) => ({ value: d.DomainName, label: d.DomainName }))}
        />
      </div>
      {state.error ? (
        <Alert type="error" title={state.error} />
      ) : !state.auth ? (
        <Spin />
      ) : !state.items?.length ? (
        <Empty description="暂无可播放的流，请先完成转码" />
      ) : (
        <>
          <iframe
            title="视频播放器"
            allow="autoplay; fullscreen"
            className="vod-player"
            referrerPolicy="no-referrer"
            src={'/play#playauth=' + encodeURIComponent(state.auth)}
          />
          <p className="vod-note">播放地址带有临时授权，请仅分享给有权观看的用户。</p>
          {state.items.map((item) => (
            <div className="vod-stream" key={item.PlayURL}>
              <Tag>{item.Definition}</Tag>
              <span>
                {item.Format.toUpperCase()} · {item.Width ? item.Width + ' × ' + item.Height + ' · ' : ''}
                {size(item.Size)}
              </span>
              <Typography.Text copyable={{ text: item.PlayURL, icon: [<LinkOutlined />, <CopyOutlined />] }}>
                复制地址
              </Typography.Text>
            </div>
          ))}
        </>
      )}
    </>
  )
}

function VideoDetails({ video, close }: { video: VideoDTO; close: () => void }) {
  const { call, writable, open } = useConsole()
  const id = video.VideoId
  const { data, error } = useQuery(() => call('GetVideoInfo', { VideoId: id }), id)
  const info = data?.Video || video
  const src = info.SourceInfo
  const jobs = useQuery(() => call('ListTranscodeTask', { VideoId: id }), id)
  const snapshots = useQuery(() => call('ListSnapshotJob', { VideoId: id }), id)
  useAutoRefresh(
    [...(jobs.data?.TranscodeTaskList || []), ...(snapshots.data?.SnapshotJobList || [])].some((t) =>
      ['submitted', 'processing'].includes(t.Status),
    ),
  )
  const ready = info.Status !== 'Uploading' && info.Status !== 'Blocked'
  const taskList = (rows: Row[] | undefined, err?: string) =>
    err ? (
      <Alert type="error" title={err} />
    ) : (
      <Table<Row>
        rowKey={(r) => r.TaskId || r.JobId}
        size="small"
        dataSource={rows}
        pagination={false}
        columns={[
          {
            title: '任务 ID',
            ellipsis: true,
            render: (_, r) => (
              <Typography.Text ellipsis copyable>
                {r.TaskId || r.JobId}
              </Typography.Text>
            ),
          },
          {
            title: '状态',
            width: 100,
            render: (_, r) => (
              <Tooltip title={r.ErrorMessage}>
                <State value={r.Status} />
              </Tooltip>
            ),
          },
          { title: '提交时间', dataIndex: 'CreationTime', width: 175, render: date },
        ]}
      />
    )
  return (
    <Drawer open onClose={close} title={info.Title} size={720}>
      {error && <Alert type="error" title={error} />}
      <Descriptions
        column={2}
        size="small"
        items={[
          { label: '视频 ID', children: <Typography.Text copyable>{id}</Typography.Text>, span: 2 },
          { label: '状态', children: <State value={info.Status} /> },
          { label: '时长', children: duration(info.Duration) },
          {
            label: '源文件',
            children: src ? src.SourceFormat.toUpperCase() + ' · ' + size(src.SourceSize) : '—',
          },
          { label: '分辨率', children: src?.SourceWidth ? src.SourceWidth + ' × ' + src.SourceHeight : '—' },
          { label: '分类', children: info.CategoryName || '未分类' },
          { label: '标签', children: info.Tags || '—' },
          { label: '描述', children: info.Description || '—', span: 2 },
        ]}
      />
      {writable && (
        <Space wrap style={{ marginBlock: 18 }}>
          <Button icon={<EditOutlined />} onClick={() => open('UpdateVideoInfo', '编辑视频', info)}>
            编辑信息
          </Button>
          {ready && (
            <>
              <Button type="primary" onClick={() => open('SubmitTranscodeJobs', '提交转码', { VideoId: id })}>
                提交转码
              </Button>
              <Button
                icon={<CameraOutlined />}
                onClick={() => open('SubmitSnapshotJob', '截图与封面', { VideoId: id })}
              >
                截图与封面
              </Button>
            </>
          )}
        </Space>
      )}
      {ready && (
        <Tabs
          destroyOnHidden
          items={[
            { key: 'play', label: '在线播放', children: <Preview key={info.Status} id={id} /> },
            {
              key: 'transcode',
              label: '转码记录',
              children: taskList(jobs.data?.TranscodeTaskList, jobs.error),
            },
            {
              key: 'snapshots',
              label: '截图记录',
              children: (
                <>
                  {taskList(snapshots.data?.SnapshotJobList, snapshots.error)}
                  <div className="vod-shots">
                    {snapshots.data?.SnapshotJobList?.flatMap((j) => j.Result?.Snapshots || []).map((x) => (
                      <a href={x.URL} key={x.Object} target="_blank" rel="noreferrer">
                        <img alt={'截图 ' + x.Id} src={x.URL} />
                      </a>
                    ))}
                  </div>
                </>
              ),
            },
            { key: 'source', label: '源文件信息', children: <pre>{JSON.stringify(src, null, 2)}</pre> },
          ]}
        />
      )}
    </Drawer>
  )
}

export function VideoLibrary({ recent = false, resume }: { recent?: boolean; resume: (id: string) => void }) {
  const { call, open, writable, refresh } = useConsole()
  const { modal, message } = App.useApp()
  const [selected, select] = useState<VideoDTO>()
  const [view, switchView] = useState('grid')
  const [page, setPage] = useState(1)
  const [filters, setFilters] = useState<Row>({})
  const limit = recent ? 4 : 12
  const params = { ...filters, PageNo: page, PageSize: limit }
  const { data, error, loading } = useQuery(async () => {
    if (!filters.Title) return call('ListVideos', params)
    const result = await call('SearchMedia', params)
    return { ...result, VideoList: result.MediaList?.map((v) => ({ ...v, VideoId: v.MediaId })) }
  }, JSON.stringify(params))
  const cats = useQuery(async () => (recent ? [] : (await call('GetCategories')).CategoryList || []))
  function flatten(rows: Category[], prefix = ''): { label: string; value: number }[] {
    return rows.flatMap((c) => [
      { label: prefix + c.CategoryName, value: c.CategoryId },
      ...flatten(c.SubCategories || [], prefix + c.CategoryName + ' / '),
    ])
  }
  const filter = (v: Row) => {
    setFilters({ ...filters, ...v })
    setPage(1)
  }
  const videos = data?.VideoList || []
  // Source-only uploads can still be probing or generating the first cover.
  useAutoRefresh(
    videos.some(
      (v) =>
        v.Status === 'Transcoding' ||
        (v.Status === 'Normal' &&
          (!v.CoverURL || !Number(v.Duration)) &&
          Date.now() - Date.parse(v.CreationTime) < 90000),
    ),
  )
  const more = (v: VideoDTO) =>
    !writable ? null : (
      <Dropdown
        trigger={['click']}
        menu={{
          items: [
            { label: '编辑信息', key: 'edit', icon: <EditOutlined /> },
            ...(v.Status === 'Blocked'
              ? []
              : v.Status === 'Uploading'
                ? [{ key: 'resume', label: '继续上传' }]
                : [
                    { key: 'transcode', label: '提交转码' },
                    { key: 'snapshot', label: '截图与封面', icon: <CameraOutlined /> },
                  ]),
            { type: 'divider' },
            { key: 'delete', label: '删除视频', danger: true, icon: <DeleteOutlined /> },
          ],
          onClick: ({ key }) => {
            const args = { VideoId: v.VideoId }
            if (key === 'edit') open('UpdateVideoInfo', '编辑视频', v)
            if (key === 'resume') resume(v.VideoId)
            if (key === 'transcode') open('SubmitTranscodeJobs', '提交转码', args)
            if (key === 'snapshot') open('SubmitSnapshotJob', '截图与封面', args)
            if (key === 'delete')
              modal.confirm({
                title: '删除「' + v.Title + '」？',
                content: '源文件、封面和转码产物将被清理，无法撤销。',
                okText: '删除',
                okButtonProps: { danger: true },
                onOk: async () => {
                  try {
                    await call('DeleteVideo', args)
                    if (videos.length === 1 && page > 1) setPage(page - 1)
                    refresh()
                    message.success('视频已删除')
                  } catch (e) {
                    message.error((e as Error).message)
                    throw e
                  }
                },
              })
          },
        }}
      >
        <Button type="text" aria-label={'管理 ' + v.Title} icon={<EllipsisOutlined />} />
      </Dropdown>
    )
  return (
    <>
      {recent ? (
        <div className="panel-head">
          <h2>最近上传</h2>
          <Button type="link" href="#videos">
            全部视频 →
          </Button>
        </div>
      ) : (
        <div className="vod-filters">
          <Input.Search
            placeholder="搜索标题、标签或描述"
            allowClear
            style={{ width: 270 }}
            onSearch={(s) => filter({ Title: s.trim() || undefined })}
          />
          <Select
            allowClear
            placeholder="全部状态"
            style={{ width: 132 }}
            options={options(['Normal', 'Uploading', 'Transcoding', 'Blocked'])}
            onChange={(Status) => filter({ Status })}
          />
          <Select
            allowClear
            placeholder="全部分类"
            style={{ width: 150 }}
            options={flatten(cats.data || [])}
            onChange={(CategoryId) => filter({ CategoryId })}
          />
          <Segmented
            value={view}
            onChange={switchView}
            options={[
              { value: 'grid', icon: <AppstoreOutlined />, label: '卡片' },
              { value: 'table', icon: <ProfileOutlined />, label: '列表' },
            ]}
          />
        </div>
      )}
      {(error || cats.error) && <Alert type="error" showIcon title={error || cats.error} />}
      <Spin spinning={loading && !data}>
        {!videos.length ? (
          <div className="panel vod-empty">
            <Empty
              description={
                filters.Title || filters.Status || filters.CategoryId ? '没有符合筛选条件的视频' : '暂无视频'
              }
            />
          </div>
        ) : view === 'grid' ? (
          <div className="vod-grid">
            {videos.map((v) => (
              <article className="vod-tile" key={v.VideoId}>
                <button aria-label={'查看 ' + v.Title} className="vod-thumb" onClick={() => select(v)}>
                  <Poster video={v} />
                </button>
                <div className="vod-caption">
                  <div>
                    <button onClick={() => select(v)} title={v.Title}>
                      {v.Title}
                    </button>
                    {more(v)}
                  </div>
                  <div>
                    <span>
                      {v.CategoryName || '未分类'} · {date(v.CreationTime).slice(5, 16)}
                    </span>
                    <State value={v.Status} />
                  </div>
                </div>
              </article>
            ))}
          </div>
        ) : (
          <section className="panel">
            <Table<VideoDTO>
              rowKey="VideoId"
              dataSource={videos}
              pagination={false}
              scroll={{ x: 830 }}
              columns={[
                {
                  title: '视频名称',
                  ellipsis: true,
                  render: (_, v) => (
                    <Button type="link" onClick={() => select(v)}>
                      {v.Title}
                    </Button>
                  ),
                },
                {
                  title: '视频 ID',
                  width: 170,
                  render: (_, v) => (
                    <Typography.Text ellipsis copyable>
                      {v.VideoId}
                    </Typography.Text>
                  ),
                },
                { title: '分类', dataIndex: 'CategoryName', render: (x) => x || '未分类' },
                { title: '时长', dataIndex: 'Duration', render: duration, width: 92 },
                { title: '状态', dataIndex: 'Status', render: (v) => <State value={v} />, width: 100 },
                { title: '上传时间', dataIndex: 'CreationTime', render: date, width: 182 },
                { title: '操作', width: 80, render: (_, v) => more(v) },
              ]}
            />
          </section>
        )}
      </Spin>
      {!recent && (
        <Pagination
          className="vod-pager"
          align="end"
          total={data?.Total}
          current={page}
          onChange={setPage}
          showSizeChanger={false}
          pageSize={limit}
          showTotal={(n) => '共 ' + n + ' 个视频'}
        />
      )}
      {selected && <VideoDetails video={selected} close={() => select(undefined)} />}
    </>
  )
}
