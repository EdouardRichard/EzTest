"use client"

import type { FormEvent } from "react"
import { useState } from "react"

import { Alert } from "@/components/ui/Alert"
import { Button } from "@/components/ui/Button"
import { Dialog } from "@/components/ui/Dialog"
import { Field } from "@/components/ui/Field"
import { Input } from "@/components/ui/Input"
import { localizeApiError } from "@/lib/api-error-messages"

import {
  type LLMModel,
  type LLMModelCapabilities,
  probeLLMModel,
  resetLLMModelParams,
  type UpdateLLMModelInput,
  updateLLMModel,
} from "./api"
import { formatTokensK, parseKInput, TOKENS_PER_K } from "./token-units"

const sourceLabels = {
  manual: "手动设置",
  probe: "实测通过",
  builtin: "内置目录",
  catalog: "网关目录",
  unknown: "待确认",
}
const probeLabels = { verified: "通过", error: "请求失败", inconclusive: "未确认" }

const DEFAULT_CONTEXT_WINDOW_TOKENS = 128_000
const DEFAULT_MAX_OUTPUT_TOKENS = 4096

export type CapabilityFlag =
  | "supports_tools"
  | "supports_vision"
  | "supports_reasoning"
  | "supports_prompt_cache"

export const CAPABILITY_FIELDS: ReadonlyArray<{ key: CapabilityFlag; label: string; id: string }> =
  [
    { key: "supports_tools", label: "支持工具", id: "llm-model-tools" },
    { key: "supports_vision", label: "支持视觉", id: "llm-model-vision" },
    { key: "supports_reasoning", label: "支持推理", id: "llm-model-reasoning" },
    { key: "supports_prompt_cache", label: "提示缓存", id: "llm-model-prompt-cache" },
  ]

/**
 * Merges the structured capability object with the legacy flat columns so a
 * partial payload (or an older API build) still renders sensible state.
 */
export function modelCapabilities(model: LLMModel | undefined): LLMModelCapabilities {
  const capabilities = model?.capabilities
  return {
    supports_tools: capabilities?.supports_tools ?? model?.supports_tools ?? false,
    supports_vision: capabilities?.supports_vision ?? model?.supports_vision ?? false,
    supports_reasoning: capabilities?.supports_reasoning ?? false,
    supports_prompt_cache: capabilities?.supports_prompt_cache ?? false,
    context_window: capabilities?.context_window ?? model?.context_window ?? 0,
  }
}

/** Raw stored context window, falling back to the capability mirror. */
export function modelContextWindow(model: LLMModel): number {
  if (model.context_window > 0) return model.context_window
  const mirrored = model.capabilities?.context_window ?? 0
  return mirrored > 0 ? mirrored : DEFAULT_CONTEXT_WINDOW_TOKENS
}

function deriveMaxInput(windowTokens: number, outputTokens: number): number {
  const output = outputTokens > 0 ? outputTokens : DEFAULT_MAX_OUTPUT_TOKENS
  return Math.max(windowTokens - output, 0)
}

/**
 * Read-only input budget: the server-derived `max_input` wins when present;
 * older payloads fall back to effective window − raw output (output 0 → 4096),
 * mirroring the backend rule (A §4.1).
 */
export function modelMaxInput(model: LLMModel): number {
  if (typeof model.max_input === "number") return model.max_input
  return deriveMaxInput(modelContextWindow(model), model.max_output)
}

type ModelEditDialogProps = {
  model: LLMModel
  onClose: () => void
  /** Called with the fresh row after a save or reset; the dialog stays open on reset. */
  onModelChange: (model: LLMModel) => void
}

/**
 * Per-model parameter editor (R-A1-1/R-A1-10). Window/output are entered in K,
 * converted to raw tokens for the API, and the derived input budget is shown
 * read-only. Capability flags and deprecation live here instead of the provider
 * configuration dialog (R-A1-7); "restore upstream" is only available while at
 * least one numeric field carries a manual override.
 */
export function ModelEditDialog({ model, onClose, onModelChange }: ModelEditDialogProps) {
  const capabilities = modelCapabilities(model)
  const [current, setCurrent] = useState(model)
  const [windowK, setWindowK] = useState(formatTokensK(model.context_window))
  const [outputK, setOutputK] = useState(formatTokensK(model.max_output))
  const [supportsTools, setSupportsTools] = useState(capabilities.supports_tools)
  const [supportsVision, setSupportsVision] = useState(capabilities.supports_vision)
  const [supportsReasoning, setSupportsReasoning] = useState(capabilities.supports_reasoning)
  const [supportsPromptCache, setSupportsPromptCache] = useState(capabilities.supports_prompt_cache)
  const [deprecated, setDeprecated] = useState(Boolean(model.deprecated))
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [probing, setProbing] = useState(false)
  const [pending, setPending] = useState(false)

  const capabilityState: Record<CapabilityFlag, boolean> = {
    supports_tools: supportsTools,
    supports_vision: supportsVision,
    supports_reasoning: supportsReasoning,
    supports_prompt_cache: supportsPromptCache,
  }

  const manualSource = current.window_source === "manual" || current.output_source === "manual"

  // Live read-only input budget. While the form is untouched the server value
  // is authoritative (it knows the effective window when the stored value is 0).
  const typedWindow = Math.round(Number(windowK) * TOKENS_PER_K)
  const typedOutput = Math.round(Number(outputK) * TOKENS_PER_K)
  const pristine =
    Number.isFinite(typedWindow) &&
    Number.isFinite(typedOutput) &&
    typedWindow === current.context_window &&
    typedOutput === current.max_output
  const maxInput =
    pristine && typeof current.max_input === "number"
      ? current.max_input
      : deriveMaxInput(
          Number.isFinite(typedWindow) && typedWindow > 0
            ? typedWindow
            : DEFAULT_CONTEXT_WINDOW_TOKENS,
          Number.isFinite(typedOutput) && typedOutput > 0 ? typedOutput : 0,
        )

  function setCapability(key: CapabilityFlag, value: boolean): void {
    switch (key) {
      case "supports_tools":
        setSupportsTools(value)
        break
      case "supports_vision":
        setSupportsVision(value)
        break
      case "supports_reasoning":
        setSupportsReasoning(value)
        break
      case "supports_prompt_cache":
        setSupportsPromptCache(value)
        break
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault()
    setError(null)
    setNotice(null)

    const window = parseKInput(windowK, "上下文窗口")
    if (!window.ok) {
      setError(window.error)
      return
    }
    const output = parseKInput(outputK, "最大输出")
    if (!output.ok) {
      setError(output.error)
      return
    }
    if (window.tokens > 0 && output.tokens > window.tokens) {
      setError("最大输出不能大于上下文窗口")
      return
    }

    // Diff capabilities against the last known server row (`current`, which a
    // successful reset replaces) so editing one flag never turns the untouched
    // catalog-owned flags into manual overrides (R2-S-01).
    const baseline = modelCapabilities(current)
    const patch: UpdateLLMModelInput = { deprecated }
    if (supportsTools !== baseline.supports_tools) patch.supports_tools = supportsTools
    if (supportsVision !== baseline.supports_vision) patch.supports_vision = supportsVision
    if (supportsReasoning !== baseline.supports_reasoning) {
      patch.supports_reasoning = supportsReasoning
    }
    if (supportsPromptCache !== baseline.supports_prompt_cache) {
      patch.supports_prompt_cache = supportsPromptCache
    }
    // Only send numeric fields that actually changed, so editing capabilities
    // never silently flips a catalog-owned value to manual.
    if (window.tokens !== current.context_window) patch.context_window = window.tokens
    if (output.tokens !== current.max_output) patch.max_output = output.tokens

    setPending(true)
    try {
      const saved = await updateLLMModel(current.config_id, current.id, patch)
      onModelChange(saved)
      onClose()
    } catch (caught) {
      setError(localizeApiError(caught).message)
    } finally {
      setPending(false)
    }
  }

  const canProbe =
    pristine &&
    !deprecated &&
    !current.deprecated &&
    current.status !== "disabled" &&
    CAPABILITY_FIELDS.every(({ key }) => capabilityState[key] === modelCapabilities(current)[key])
  async function handleProbe(): Promise<void> {
    setError(null)
    setNotice(null)
    setPending(true)
    setProbing(true)
    try {
      const { model: saved, checks } = await probeLLMModel(current.config_id, current.id)
      const resolved = modelCapabilities(saved)
      setCurrent(saved)
      setSupportsTools(resolved.supports_tools)
      setSupportsVision(resolved.supports_vision)
      setSupportsReasoning(resolved.supports_reasoning)
      onModelChange(saved)
      setNotice(
        `视觉${probeLabels[checks.vision]} · 工具${probeLabels[checks.tools]} · 推理${probeLabels[checks.reasoning]}。已保留手动设置，未确认项沿用原值。`,
      )
    } catch (caught) {
      setError(localizeApiError(caught).message)
    } finally {
      setPending(false)
      setProbing(false)
    }
  }

  async function handleReset(): Promise<void> {
    setError(null)
    setNotice(null)
    setPending(true)
    try {
      const reset = await resetLLMModelParams(current.config_id, current.id)
      const resetCapabilities = modelCapabilities(reset)
      setCurrent(reset)
      setWindowK(formatTokensK(reset.context_window))
      setOutputK(formatTokensK(reset.max_output))
      setSupportsTools(resetCapabilities.supports_tools)
      setSupportsVision(resetCapabilities.supports_vision)
      setSupportsReasoning(resetCapabilities.supports_reasoning)
      setSupportsPromptCache(resetCapabilities.supports_prompt_cache)
      setDeprecated(Boolean(reset.deprecated))
      onModelChange(reset)
      setNotice("已恢复上游值")
    } catch (caught) {
      setError(localizeApiError(caught).message)
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title="编辑模型参数"
      description={`调整「${model.model}」的上下文窗口与最大输出；1K = 1000 tokens。`}
      className="max-h-[94dvh] max-w-[min(92vw,42rem)]! overflow-y-auto"
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={pending}>
            取消
          </Button>
          <Button
            variant="secondary"
            onClick={() => void handleReset()}
            disabled={pending || !manualSource}
          >
            恢复上游值
          </Button>
          <Button type="submit" form="llm-model-edit-form" disabled={pending}>
            {pending ? "保存中…" : "保存"}
          </Button>
        </>
      }
    >
      <form
        id="llm-model-edit-form"
        onSubmit={handleSubmit}
        className="flex flex-col gap-4"
        noValidate
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            id="llm-model-window-k"
            label="上下文窗口 (K)"
            hint="模型总容量，输入输出共享；0 = 自动。"
          >
            <Input
              id="llm-model-window-k"
              type="number"
              min={0}
              step="0.001"
              value={windowK}
              onChange={(event) => setWindowK(event.target.value)}
            />
          </Field>
          <Field
            id="llm-model-output-k"
            label="最大输出 (K)"
            hint="单次回复上限；0 = 自动（回退 4K）。"
          >
            <Input
              id="llm-model-output-k"
              type="number"
              min={0}
              step="0.001"
              value={outputK}
              onChange={(event) => setOutputK(event.target.value)}
            />
          </Field>
        </div>

        <Field
          id="llm-model-max-input"
          label="最大输入"
          hint="只读派生：上下文窗口 − 最大输出（输出为 0 时按 4096 计）。"
        >
          <Input
            id="llm-model-max-input"
            readOnly
            value={`${formatTokensK(maxInput)}K`}
            aria-readonly="true"
            className="bg-muted"
          />
        </Field>

        <fieldset className="rounded-md border border-border px-3 py-2">
          <legend className="px-1 text-xs font-medium text-foreground">模型能力</legend>
          <div className="grid gap-3 text-xs text-foreground sm:grid-cols-2">
            {CAPABILITY_FIELDS.map((field) => (
              <div key={field.key} className="flex items-center justify-between gap-2">
                <label htmlFor={field.id} className="flex items-center gap-2">
                  <input
                    id={field.id}
                    type="checkbox"
                    checked={capabilityState[field.key]}
                    disabled={pending}
                    onChange={(event) => setCapability(field.key, event.target.checked)}
                  />
                  {field.label}
                </label>
                <span className="text-[11px] text-muted-foreground">
                  {capabilityState[field.key] !== modelCapabilities(current)[field.key]
                    ? "待保存"
                    : sourceLabels[
                        current[`${field.key}_source`] ??
                          current.capabilities?.[`${field.key}_source`] ??
                          current.source
                      ]}
                </span>
              </div>
            ))}
          </div>
          <label
            htmlFor="llm-model-deprecated"
            className="mt-2 flex items-center gap-2 text-xs text-foreground"
          >
            <input
              id="llm-model-deprecated"
              type="checkbox"
              checked={deprecated}
              disabled={pending}
              onChange={(event) => setDeprecated(event.target.checked)}
            />
            已下线（deprecated）
          </label>
        </fieldset>

        <div className="flex flex-wrap items-center gap-3 rounded-md bg-muted p-3">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleProbe()}
            disabled={pending || !canProbe}
          >
            {probing ? "探测中…" : "一键探测能力"}
          </Button>
          <p className="min-w-48 flex-1 text-xs text-muted-foreground">
            {canProbe
              ? "向当前网关发送 3 次合成测试，可能计费。通过后自动记录，保留手动设置。"
              : "请先保存修改并确认模型已启用。"}
          </p>
        </div>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        {notice ? (
          <p role="status" className="text-xs text-foreground">
            {notice}
          </p>
        ) : null}
      </form>
    </Dialog>
  )
}
