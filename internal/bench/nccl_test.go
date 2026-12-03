package bench

import (
	"reflect"
	"testing"
)

func TestForwardedEnv(t *testing.T) {
	got := forwardedEnv([]string{"PATH=/bin", "NCCL_DEBUG=INFO", "NCCL_ALGO=Ring", "NCCL_IB_HCA=mlx5_0,mlx5_1", "NCCL_X=it's"})
	want := `env 'NCCL_ALGO=Ring' 'NCCL_IB_HCA=mlx5_0,mlx5_1' 'NCCL_X=it'\''s' `
	if got != want {
		t.Errorf("forwardedEnv = %q, want %q", got, want)
	}
	if got := forwardedEnv([]string{"PATH=/bin", "NCCL_DEBUG=INFO"}); got != "" {
		t.Errorf("forwardedEnv without settings = %q, want empty", got)
	}
}

func TestMergeVars(t *testing.T) {
	got := mergeVars(
		map[string]string{"NCCL_IB_QPS_PER_CONNECTION": "2", "NCCL_IB_HCA": "mlx5_0"},
		map[string]string{"NCCL_IB_QPS_PER_CONNECTION": "4", "NCCL_NCHANNELS_PER_NET_PEER": "8"},
	)
	want := map[string]string{"NCCL_IB_QPS_PER_CONNECTION": "4", "NCCL_IB_HCA": "mlx5_0", "NCCL_NCHANNELS_PER_NET_PEER": "8"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mergeVars = %v, want %v", got, want)
	}
	if got := mergeVars(nil, nil); got != nil {
		t.Errorf("mergeVars(nil, nil) = %v, want nil", got)
	}
}
