import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, BatchState } from './api'

export function useBatchCheck(token: string, onComplete: () => Promise<void>, onError: (message: string) => void) {
  const [batch, setBatch] = useState<BatchState | null>(null)
  const [starting, setStarting] = useState(false)
  const [pollTick, setPollTick] = useState(0)
  const completeRef = useRef(onComplete)
  const errorRef = useRef(onError)
  useEffect(() => { completeRef.current = onComplete }, [onComplete])
  useEffect(() => { errorRef.current = onError }, [onError])

  useEffect(() => {
    let cancelled = false
    let sawRunning = pollTick > 0
    let timer: number | undefined
    const poll = async () => {
      try {
        const res = await api.checkAllStatus(token)
        if (cancelled) return
        setBatch(res.data || null)
        if (res.data?.running) {
          sawRunning = true
          timer = window.setTimeout(poll, 1000)
        } else if (sawRunning) {
          await completeRef.current()
        }
      } catch (e) {
        if (cancelled) return
        errorRef.current(e instanceof ApiError ? e.message : '同步测活进度失败')
        if(e instanceof ApiError && e.status===401){setBatch(null);return}
        if(e instanceof ApiError && e.status===503){setBatch(prev=>prev?{...prev,running:false,status:'failed',error:e.message}:null);sawRunning=true}
        if (sawRunning) timer = window.setTimeout(poll, 2000)
      }
    }
    void poll()
    return () => {
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
  }, [token, pollTick])

  const start = useCallback(async (proxies?: string[]) => {
    setStarting(true)
    try {
      const res = proxies === undefined
        ? await api.startCheckAll(token)
        : await api.startCheckSelected(token, proxies)
      setBatch(res.data || null)
      setPollTick((n) => n + 1)
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) setPollTick((n) => n + 1)
      throw e
    } finally {
      setStarting(false)
    }
  }, [token])

  return { batch, starting, busy: starting || Boolean(batch?.running), start }
}
