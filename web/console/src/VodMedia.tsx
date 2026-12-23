import { useLocale } from './i18n'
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
import { useConsole, useQuery, type Row } from './api'
import type { Category, VideoDTO } from '../../../sdk/typescript/src/vod-types.ts'

export function duration(value: string | number = 0) {
  const n = Math.round(Number(value))
  if (!n) return Number(value) > 0 ? '00:01' : '—'
  return [Math.floor(n / 3600) || null, Math.floor(n / 60) % 60, n % 60]
    .filter((x) => x !== null)
    .map((x) => String(x).padStart(2, '0'))
    .join(':')
}
export function State({ value }: { value: string }) {
  const { label } = useLocale()
  const color = ['Normal', 'enabled', 'success', 'Success'].includes(value)
    ? 'success'
    : ['fail', 'Blocked', 'Failed', 'failed'].includes(value)
      ? 'error'
      : ['Transcoding', 'submitted', 'processing', 'Pending', 'pending'].includes(value)
        ? 'processing'
        : 'default'
  return (
    <Tag color={color} variant="filled">
      {label(value)}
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
  const { t, size, locale } = useLocale()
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
        <h2>{t.playback}</h2>
        <Select
          allowClear
          placeholder={t.defaultDomain}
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
        <Empty description={t.noStreams} />
      ) : (
        <>
          <iframe
            title={t.playerTitle}
            lang={locale}
            data-messages={JSON.stringify(t.player)}
            allow="autoplay; fullscreen"
            className="vod-player"
            referrerPolicy="no-referrer"
            src={'/play#playauth=' + encodeURIComponent(state.auth)}
          />
          <p className="vod-note">{t.shareTip}</p>
          {state.items.map((item) => (
            <div className="vod-stream" key={item.PlayURL}>
              <Tag>{item.Definition}</Tag>
              <span>
                {item.Format.toUpperCase()} · {item.Width ? item.Width + ' × ' + item.Height + ' · ' : ''}
                {size(item.Size)}
              </span>
              <Typography.Text copyable={{ text: item.PlayURL, icon: [<LinkOutlined />, <CopyOutlined />] }}>
                {t.copyUrl}
              </Typography.Text>
            </div>
          ))}
        </>
      )}
    </>
  )
}

function VideoDetails({ video, close }: { video: VideoDTO; close: () => void }) {
  const { t, date, size } = useLocale()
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
            title: t.taskId,
            ellipsis: true,
            render: (_, r) => (
              <Typography.Text ellipsis copyable>
                {r.TaskId || r.JobId}
              </Typography.Text>
            ),
          },
          {
            title: t.status,
            width: 150,
            render: (_, r) => (
              <Tooltip title={r.ErrorMessage}>
                <State value={r.Status} />
              </Tooltip>
            ),
          },
          { title: t.submitted, dataIndex: 'CreationTime', width: 195, render: date },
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
          { label: t.videoId, children: <Typography.Text copyable>{id}</Typography.Text>, span: 2 },
          { label: t.status, children: <State value={info.Status} /> },
          { label: t.duration, children: duration(info.Duration) },
          {
            label: t.sourceFile,
            children: src ? src.SourceFormat.toUpperCase() + ' · ' + size(src.SourceSize) : '—',
          },
          {
            label: t.resolution,
            children: src?.SourceWidth ? src.SourceWidth + ' × ' + src.SourceHeight : '—',
          },
          { label: t.category, children: info.CategoryName || t.uncategorized },
          { label: t.tags, children: info.Tags || '—' },
          { label: t.description, children: info.Description || '—', span: 2 },
        ]}
      />
      {writable && (
        <Space wrap style={{ marginBlock: 18 }}>
          <Button icon={<EditOutlined />} onClick={() => open('UpdateVideoInfo', t.editVideo, info)}>
            {t.editInfo}
          </Button>
          {ready && (
            <>
              <Button
                type="primary"
                onClick={() => open('SubmitTranscodeJobs', t.submitTranscode, { VideoId: id })}
              >
                {t.submitTranscode}
              </Button>
              <Button
                icon={<CameraOutlined />}
                onClick={() => open('SubmitSnapshotJob', t.snapshots, { VideoId: id })}
              >
                {t.snapshots}
              </Button>
            </>
          )}
        </Space>
      )}
      {ready && (
        <Tabs
          destroyOnHidden
          items={[
            { key: 'play', label: t.play, children: <Preview key={info.Status} id={id} /> },
            {
              key: 'transcode',
              label: t.transcodeHistory,
              children: taskList(jobs.data?.TranscodeTaskList, jobs.error),
            },
            {
              key: 'snapshots',
              label: t.snapshotHistory,
              children: (
                <>
                  {taskList(snapshots.data?.SnapshotJobList, snapshots.error)}
                  <div className="vod-shots">
                    {snapshots.data?.SnapshotJobList?.flatMap((j) => j.Result?.Snapshots || []).map((x) => (
                      <a href={x.URL} key={x.Object} target="_blank" rel="noreferrer">
                        <img alt={t.snapshotAlt(x.Id)} src={x.URL} />
                      </a>
                    ))}
                  </div>
                </>
              ),
            },
            { key: 'source', label: t.sourceInfo, children: <pre>{JSON.stringify(src, null, 2)}</pre> },
          ]}
        />
      )}
    </Drawer>
  )
}

export function VideoLibrary({ recent = false, resume }: { recent?: boolean; resume: (id: string) => void }) {
  const { t, date, shortDate, options } = useLocale()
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
            { label: t.editInfo, key: 'edit', icon: <EditOutlined /> },
            ...(v.Status === 'Blocked'
              ? []
              : v.Status === 'Uploading'
                ? [{ key: 'resume', label: t.resume }]
                : [
                    { key: 'transcode', label: t.submitTranscode },
                    { key: 'snapshot', label: t.snapshots, icon: <CameraOutlined /> },
                  ]),
            { type: 'divider' },
            { key: 'delete', label: t.deleteVideo, danger: true, icon: <DeleteOutlined /> },
          ],
          onClick: ({ key }) => {
            const args = { VideoId: v.VideoId }
            if (key === 'edit') open('UpdateVideoInfo', t.editVideo, v)
            if (key === 'resume') resume(v.VideoId)
            if (key === 'transcode') open('SubmitTranscodeJobs', t.submitTranscode, args)
            if (key === 'snapshot') open('SubmitSnapshotJob', t.snapshots, args)
            if (key === 'delete')
              modal.confirm({
                title: t.confirmDeleteVideo(v.Title),
                content: t.deleteWarning,
                okText: t.remove,
                okButtonProps: { danger: true },
                onOk: async () => {
                  try {
                    await call('DeleteVideo', args)
                    if (videos.length === 1 && page > 1) setPage(page - 1)
                    refresh()
                    message.success(t.videoDeleted)
                  } catch (e) {
                    message.error((e as Error).message)
                    throw e
                  }
                },
              })
          },
        }}
      >
        <Button type="text" aria-label={t.manageVideo(v.Title)} icon={<EllipsisOutlined />} />
      </Dropdown>
    )
  return (
    <>
      {recent ? (
        <div className="panel-head">
          <h2>{t.recentUploads}</h2>
          <Button type="link" href="#videos">
            {t.allVideos} →
          </Button>
        </div>
      ) : (
        <div className="vod-filters">
          <Input.Search
            placeholder={t.searchLibrary}
            allowClear
            style={{ width: 270 }}
            onSearch={(s) => filter({ Title: s.trim() || undefined })}
          />
          <Select
            allowClear
            placeholder={t.allStatuses}
            style={{ width: 170 }}
            options={options(['Normal', 'Uploading', 'Transcoding', 'Blocked'])}
            onChange={(Status) => filter({ Status })}
          />
          <Select
            allowClear
            placeholder={t.allCategories}
            style={{ width: 150 }}
            options={flatten(cats.data || [])}
            onChange={(CategoryId) => filter({ CategoryId })}
          />
          <Segmented
            value={view}
            onChange={switchView}
            options={[
              { value: 'grid', icon: <AppstoreOutlined />, label: t.grid },
              { value: 'table', icon: <ProfileOutlined />, label: t.list },
            ]}
          />
        </div>
      )}
      {(error || cats.error) && <Alert type="error" showIcon title={error || cats.error} />}
      <Spin spinning={loading && !data}>
        {!videos.length ? (
          <div className="panel vod-empty">
            <Empty
              description={filters.Title || filters.Status || filters.CategoryId ? t.noMatches : t.noVideos}
            />
          </div>
        ) : view === 'grid' ? (
          <div className="vod-grid">
            {videos.map((v) => (
              <article className="vod-tile" key={v.VideoId}>
                <button aria-label={t.viewVideo(v.Title)} className="vod-thumb" onClick={() => select(v)}>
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
                      {v.CategoryName || t.uncategorized} · {shortDate(v.CreationTime)}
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
                  title: t.videoName,
                  ellipsis: true,
                  render: (_, v) => (
                    <Button type="link" onClick={() => select(v)}>
                      {v.Title}
                    </Button>
                  ),
                },
                {
                  title: t.videoId,
                  width: 170,
                  render: (_, v) => (
                    <Typography.Text ellipsis copyable>
                      {v.VideoId}
                    </Typography.Text>
                  ),
                },
                { title: t.category, dataIndex: 'CategoryName', render: (x) => x || t.uncategorized },
                { title: t.duration, dataIndex: 'Duration', render: duration, width: 92 },
                { title: t.status, dataIndex: 'Status', render: (v) => <State value={v} />, width: 150 },
                { title: t.uploaded, dataIndex: 'CreationTime', render: date, width: 195 },
                { title: t.actions, width: 90, render: (_, v) => more(v) },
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
          showTotal={(n) => t.videoCount(n)}
        />
      )}
      {selected && <VideoDetails video={selected} close={() => select(undefined)} />}
    </>
  )
}
