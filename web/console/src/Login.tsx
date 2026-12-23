import { useLocale, LanguageMenu } from './i18n'
import { useEffect, useState } from 'react'
import { Alert, Button, Form, Input, Popover } from 'antd'
import { ArrowRightOutlined, KeyOutlined, LockOutlined, QuestionCircleOutlined } from '@ant-design/icons'
import { isVod, service, post, type Session } from './api'

export function Brand() {
  return (
    <div className="brand">
      <img src="/console/openvaas.svg" width="34" height="34" alt="" />
      OpenVaaS
    </div>
  )
}

function Frames() {
  return (
    <svg className="frames" viewBox="0 0 720 440" aria-hidden>
      <defs>
        <linearGradient id="edge" x2=".7" y2="1">
          <stop stopColor="#89faff" />
          <stop offset=".48" stopColor="#4279ff" />
          <stop offset="1" stopColor="#9d83ff" />
        </linearGradient>
        <linearGradient id="pane" x1=".12" y1="0" x2=".9" y2="1">
          <stop stopColor="#62efff" />
          <stop offset=".45" stopColor="#3b73fb" />
          <stop offset="1" stopColor="#4f32cb" />
        </linearGradient>
        <linearGradient id="play" x2="1" y2=".9">
          <stop stopColor="white" />
          <stop offset="1" stopColor="#95eaff" />
        </linearGradient>
        <pattern id="dots" width="24" height="24" patternUnits="userSpaceOnUse">
          <circle cx="1" cy="1" r="1" fill="#92baff" opacity=".32" />
        </pattern>
      </defs>
      <rect width="720" height="440" fill="url(#dots)" />
      <g fill="none" stroke="#5795ff" strokeWidth=".8" opacity=".43">
        {[0, 1, 2, 3, 4, 5, 6, 7].map((i) => (
          <path
            key={i}
            d={'M-10 ' + (252 + i * 10) + ' Q170 ' + (100 + i * 14) + ' 336 239 T740 ' + (110 + i * 13)}
          />
        ))}
      </g>
      {Array.from({ length: 97 }, (_, i) => (
        <rect
          key={i}
          x={i * 7.5}
          y={211}
          width="2.2"
          height={6 + Math.pow(Math.sin(i * 0.33), 2) * 44 * Math.pow(Math.cos(i * 1.5), 2)}
          fill="#83d8ff"
          opacity=".55"
          transform={'rotate(' + (i % 2 ? 180 : 0) + ' ' + i * 7.5 + ' 212)'}
        />
      ))}
      {Array.from({ length: 10 }, (_, i) => (
        <g key={i} transform={'translate(' + (130 + i * 23) + ' ' + (157 + i * 6) + ') skewY(-23)'}>
          <rect
            width="242"
            height="186"
            rx="23"
            fill="url(#pane)"
            fillOpacity={i === 9 ? 0.91 : 0.05 + i * 0.017}
            stroke="url(#edge)"
            strokeWidth={i === 9 ? 2.5 : 1.5}
            strokeOpacity={0.28 + 0.08 * i}
          />
          {i === 9 && (
            <>
              <path
                fill="#1628cc"
                opacity=".24"
                d="M99 55Q92 51 92 62V137Q92 148 103 141L165 104Q173 98 164 93Z"
              />
              <path fill="url(#play)" d="M99 49Q90 44 90 56V130Q90 142 101 135L163 98Q171 92 162 87Z" />
              <rect x="10" y="10" width="222" height="166" rx="16" fill="none" stroke="white" opacity=".22" />
            </>
          )}
        </g>
      ))}
      <g fill="#acddff">
        {[
          [94, 115],
          [614, 79],
          [235, 372],
          [612, 312],
        ].map(([x, y]) => (
          <path
            key={x}
            transform={'translate(' + x + ',' + y + ')'}
            d="M-7 0L-1 -1 0 -7 1 -1 7 0 1 1 0 7 -1 1Z"
          />
        ))}
      </g>
    </svg>
  )
}

export default function Login({ onLogin }: { onLogin: (session: Session) => void }) {
  const { t } = useLocale()
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [form] = Form.useForm()
  useEffect(() => {
    setError('')
    const invalid = form
      .getFieldsError()
      .filter((field) => field.errors.length)
      .map((field) => field.name)
    if (invalid.length) void form.validateFields(invalid).catch(() => {})
  }, [form, t])
  async function login(values: Record<string, string>) {
    setLoading(true)
    setError('')
    try {
      onLogin(await post<Session>('login', values, t))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setLoading(false)
    }
  }
  return (
    <main className="login">
      <section className="hero">
        <Brand />
        <div className="art">
          <Frames />
          <h1>{isVod ? t.vodService : t.mpsService}</h1>
          <p>{isVod ? t.vodIntro : t.mpsIntro}</p>
        </div>
        <div className="hero-foot">
          OPENVAAS　 /　 {isVod ? 'VIDEO ON DEMAND' : 'MEDIA PROCESSING SERVICE'}
        </div>
      </section>
      <section className="signin">
        <LanguageMenu />
        <Form form={form} layout="vertical" onFinish={login} requiredMark={false} size="large">
          <div className="mobile">
            <Brand />
          </div>
          <div className="eyebrow">{service} CONSOLE</div>
          <h1>{t.signIn}</h1>
          <p>{t.loginHint}</p>
          <Form.Item label="AccessKey ID" name="AccessKeyId" rules={[{ required: true, message: t.enterId }]}>
            <Input prefix={<KeyOutlined />} placeholder={t.enterId} autoComplete="username" />
          </Form.Item>
          <Form.Item
            label="AccessKey Secret"
            name="AccessKeySecret"
            rules={[{ required: true, message: t.enterSecret }]}
          >
            <Input.Password prefix={<LockOutlined />} placeholder={t.enterSecret} autoComplete="off" />
          </Form.Item>
          {error && <Alert type="error" showIcon title={error} />}
          <Button block type="primary" htmlType="submit" loading={loading}>
            {t.signIn} <ArrowRightOutlined />
          </Button>
          <Popover
            trigger="click"
            placement="bottom"
            content={<div style={{ maxWidth: 268 }}>{t.keyHelp}</div>}
          >
            <Button type="link" icon={<QuestionCircleOutlined />}>
              {t.getKey}
            </Button>
          </Popover>
        </Form>
      </section>
    </main>
  )
}
